package biz

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"dev_orchestrator/internal/ai/prompts"
	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/enum"
	"dev_orchestrator/internal/platform/git"
	"dev_orchestrator/internal/platform/github"
	"dev_orchestrator/internal/repo"
)

const maxDiff = 200 << 10

type reviewData struct {
	writeData
	HeadSHA string
	CIState enum.CIState
	Diff    string
}

func (e *Engine) review(ctx context.Context, t *dto.Task) error {
	data, err := e.reviewInput(ctx, t)
	if err != nil {
		return err
	}
	prompt, err := prompts.Render("review.md", data)
	if err != nil {
		return err
	}
	out, quota, err := e.runAgent(ctx, t, enum.RoleReview, prompt, "review_result.json")
	if quota {
		return e.move(ctx, t, enum.TaskQuotaPaused, func(p *dto.TaskPatch) { p.ResumeState = new(enum.TaskReviewing) })
	}
	if err != nil {
		return err
	}
	var res dto.ReviewResult
	if err := strictJSON(out, &res); err != nil {
		return fmt.Errorf("parse review result: %w", err)
	}
	if err := res.Validate(len(data.Analysis.AcceptanceCriteria)); err != nil {
		return fmt.Errorf("invalid review result: %w", err)
	}
	return e.db.Tx(ctx, func(ctx context.Context) error {
		err := e.db.CreateReview(ctx, dto.Review{TaskID: t.ID, Round: t.ReviewRounds, HeadSha: t.HeadSha,
			ReqVersion: data.Version, CiState: data.CIState, Verdict: res.Verdict,
			BlockingCount: res.BlockingCount(), Result: res, AgentRunID: e.lastRunID(ctx, t)})
		if err != nil {
			return err
		}
		to, mut := e.afterReview(t, res)
		return e.move(ctx, t, to, mut)
	})
}

// afterReview applies spec §4.9: pass waits for merge approval, fail fixes or asks, uncertain blocks.
func (e *Engine) afterReview(t *dto.Task, res dto.ReviewResult) (enum.TaskState, func(*dto.TaskPatch)) {
	w := e.cfg.Workflow
	switch {
	case res.Verdict == enum.VerdictUncertain:
		return enum.TaskBlocked, nil
	case res.Verdict == enum.VerdictPass && res.BlockingCount() == 0:
		return enum.TaskAwaitingMerge, func(p *dto.TaskPatch) { p.LastError = new("") }
	case w.AutoFix && t.FixCount < w.MaxFixAttempts && t.ReviewRounds < w.MaxReviewRounds:
		return enum.TaskFixing, func(p *dto.TaskPatch) { p.AddFixCount = 1; p.LastError = new("") }
	}
	return enum.TaskAwaitingDecision, func(p *dto.TaskPatch) { p.WaitReason = new(enum.WaitReviewFailed); p.LastError = new("") }
}

func (e *Engine) lastRunID(ctx context.Context, t *dto.Task) int {
	run, err := e.db.LatestAgentRun(ctx, t.ID, "", enum.RoleReview)
	if err != nil {
		return 0
	}
	return run.ID
}

func (e *Engine) reviewInput(ctx context.Context, t *dto.Task) (reviewData, error) {
	w, err := e.writeInput(ctx, t)
	if err != nil {
		return reviewData{}, err
	}
	diff, err := git.Diff(ctx, t.WorktreePath, e.repo(t).BaseBranch)
	if err != nil {
		return reviewData{}, err
	}
	if len(diff) > maxDiff {
		diff = diff[:maxDiff] + "\n…（diff 过长已截断，请直接阅读工作区代码）"
	}
	state, _, err := e.gh.CIState(ctx, t.Repo, t.HeadSha)
	if err != nil {
		return reviewData{}, err
	}
	if state == enum.CINone {
		state = enum.CIAbsent
	}
	return reviewData{writeData: w, HeadSHA: t.HeadSha, CIState: state, Diff: diff}, nil
}

// watchHead invalidates the merge approval wait when the PR head moves or the PR is closed.
func (e *Engine) watchHead(ctx context.Context, t *dto.Task) error {
	pr, err := e.gh.GetPR(ctx, t.Repo, deref(t.PrNumber))
	if err != nil {
		return err
	}
	switch {
	case pr.GetMerged() || enum.IssueState(pr.GetState()) == enum.IssueClosed:
		return e.move(ctx, t, enum.TaskManual, nil)
	case pr.GetHead().GetSHA() != t.HeadSha:
		return e.move(ctx, t, enum.TaskCIPending, func(p *dto.TaskPatch) {
			p.HeadSha = new(pr.GetHead().GetSHA())
			p.PushedAt = new(e.now())
		})
	}
	return e.reschedule(ctx, t, e.cfg.Workflow.CIPollInterval)
}

func (e *Engine) merge(ctx context.Context, t *dto.Task) error {
	pr, err := e.gh.GetPR(ctx, t.Repo, deref(t.PrNumber))
	if err != nil {
		return err
	}
	if pr.GetMerged() {
		return e.move(ctx, t, enum.TaskClosing, func(p *dto.TaskPatch) { p.MergeSha = new(pr.GetMergeCommitSHA()) })
	}
	reason, err := e.mergeBlocker(ctx, t)
	if err != nil {
		return err
	}
	switch {
	case reason != "":
	case pr.GetHead().GetSHA() != t.HeadSha:
		reason = "PR 当前提交与审核提交不一致"
	case pr.GetBase().GetRef() != e.repo(t).BaseBranch:
		reason = "PR 目标分支不是 " + e.repo(t).BaseBranch
	case pr.Mergeable != nil && !*pr.Mergeable:
		reason = "PR 当前不可合并（可能有冲突）"
	}
	if reason != "" {
		return e.move(ctx, t, enum.TaskAwaitingDecision, func(p *dto.TaskPatch) { p.WaitReason = new(enum.WaitMergeBlocked); p.LastError = new(reason) })
	}
	if pr.GetDraft() {
		if err := e.gh.MarkReady(ctx, pr.GetNodeID()); err != nil {
			return err
		}
	}
	sha, err := e.gh.SquashMerge(ctx, t.Repo, deref(t.PrNumber), t.HeadSha)
	switch github.StatusCode(err) {
	case 0:
	case http.StatusConflict:
		return e.move(ctx, t, enum.TaskReviewing, func(p *dto.TaskPatch) { p.AddReviewRounds = 1 })
	case http.StatusMethodNotAllowed:
		return e.move(ctx, t, enum.TaskAwaitingDecision, func(p *dto.TaskPatch) { p.WaitReason = new(enum.WaitMergeBlocked); p.LastError = new(err.Error()) })
	}
	if err != nil {
		return err
	}
	return e.move(ctx, t, enum.TaskClosing, func(p *dto.TaskPatch) { p.MergeSha = new(sha) })
}

// mergeBlocker checks the stored merge conditions (spec §4.12); "" means mergeable.
func (e *Engine) mergeBlocker(ctx context.Context, t *dto.Task) (string, error) {
	rv, err := e.db.LatestReview(ctx, t.ID, "")
	if errors.Is(err, repo.ErrNotFound) {
		return "没有 Review 记录", nil
	}
	if err != nil {
		return "", err
	}
	ap, err := e.db.LatestApproval(ctx, t.ID, enum.ActApproveMerge)
	if errors.Is(err, repo.ErrNotFound) {
		return "没有合并审批", nil
	}
	if err != nil {
		return "", err
	}
	switch {
	case t.ApprovedReqVersion == nil || rv.ReqVersion != *t.ApprovedReqVersion:
		return "Review 针对的不是已批准的需求版本", nil
	case rv.Verdict != enum.VerdictPass || rv.BlockingCount > 0:
		return "最新 Review 未通过", nil
	case rv.CiState != enum.CISuccess && rv.CiState != enum.CIAbsent:
		return "最新 Review 时 CI 未通过", nil
	case rv.HeadSha != t.HeadSha || ap.HeadSha != t.HeadSha:
		return "Review 或合并审批针对的不是当前提交", nil
	}
	return "", nil
}

func (e *Engine) close(ctx context.Context, t *dto.Task) error {
	is, err := e.gh.GetIssue(ctx, t.Repo, t.IssueNumber)
	if err != nil {
		return err
	}
	if enum.IssueState(is.GetState()) == enum.IssueOpen {
		if err := e.gh.CloseIssue(ctx, t.Repo, t.IssueNumber); err != nil {
			return err
		}
	}
	if e.repo(t).Clean == enum.CleanImmediate {
		if err := e.clean(ctx, t, true); err != nil {
			return err
		}
	}
	return e.db.Tx(ctx, func(ctx context.Context) error {
		if err := e.comment(ctx, t, "merged", fmt.Sprintf("已合并 PR #%d。", deref(t.PrNumber))); err != nil {
			return err
		}
		return e.move(ctx, t, enum.TaskCompleted, nil)
	})
}

// watchManual waits until the owner merges or closes the PR by hand.
func (e *Engine) watchManual(ctx context.Context, t *dto.Task) error {
	if t.PrNumber == nil {
		return e.move(ctx, t, enum.TaskCompleted, nil)
	}
	pr, err := e.gh.GetPR(ctx, t.Repo, *t.PrNumber)
	if err != nil {
		return err
	}
	if !pr.GetMerged() && enum.IssueState(pr.GetState()) != enum.IssueClosed {
		return e.reschedule(ctx, t, e.cfg.Workflow.CIPollInterval)
	}
	if e.repo(t).Clean == enum.CleanImmediate {
		if err := e.clean(ctx, t, pr.GetMerged()); err != nil {
			return err
		}
	}
	return e.move(ctx, t, enum.TaskCompleted, nil)
}

// cleanup removes worktrees of finished tasks older than their repository's retain_days.
func (e *Engine) cleanup(ctx context.Context) {
	done, err := e.db.UncleanedTasks(ctx, append([]enum.TaskState{enum.TaskFailed}, terminal...))
	if err != nil {
		slog.Error("query cleanup", "err", err)
		return
	}
	for _, t := range done {
		r, ok := e.cfg.Repo(t.Repo)
		if !ok || r.Clean == enum.CleanNone || e.now().Sub(*t.FinishedAt) < time.Duration(r.RetainDays)*24*time.Hour {
			continue
		}
		if err := e.clean(ctx, t, r.Clean == enum.CleanRetain && t.MergeSha != ""); err != nil {
			slog.Error("clean workspace", "task", t.ID, "err", err)
		}
	}
}

// clean deletes the worktree and local branch, and the remote branch when deleteRemote.
func (e *Engine) clean(ctx context.Context, t *dto.Task, deleteRemote bool) error {
	if err := git.RemoveWorktree(ctx, e.repo(t).LocalPath, t.WorktreePath, t.Branch); err != nil {
		return err
	}
	if deleteRemote {
		if err := e.gh.DeleteBranch(ctx, t.Repo, t.Branch); err != nil {
			return err
		}
	}
	_, err := e.db.UpdateTask(ctx, t.ID, "", 0, dto.TaskPatch{WorkspaceCleanedAt: new(e.now())})
	return err
}
