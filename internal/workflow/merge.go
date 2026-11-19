package workflow

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"dev_orchestrator/internal/agent"
	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/approval"
	"dev_orchestrator/internal/ent/agentrun"
	"dev_orchestrator/internal/ent/review"
	"dev_orchestrator/internal/ent/task"
	"dev_orchestrator/internal/github"
	"dev_orchestrator/internal/gitx"
	"dev_orchestrator/internal/prompts"
	"dev_orchestrator/internal/types"
)

const maxDiff = 200 << 10

type reviewData struct {
	writeData
	HeadSHA string
	CIState string
	Diff    string
}

func (e *Engine) review(ctx context.Context, t *ent.Task) error {
	data, err := e.reviewInput(ctx, t)
	if err != nil {
		return err
	}
	prompt, err := prompts.Render("review.md", data)
	if err != nil {
		return err
	}
	out, quota, err := e.runAgent(ctx, t, agent.RoleReview, prompt, "review_result.json")
	if quota {
		return e.commit(ctx, t, QuotaPaused, func(u *ent.TaskUpdate) { u.SetResumeState(Reviewing) })
	}
	if err != nil {
		return err
	}
	var res types.ReviewResult
	if err := strictJSON(out, &res); err != nil {
		return fmt.Errorf("parse review result: %w", err)
	}
	if err := res.Validate(len(data.Analysis.AcceptanceCriteria)); err != nil {
		return fmt.Errorf("invalid review result: %w", err)
	}
	return e.tx(ctx, func(tx *ent.Tx) error {
		err := tx.Review.Create().SetTaskID(t.ID).SetRound(t.ReviewRounds).SetHeadSha(t.HeadSha).
			SetReqVersion(data.Version).SetCiState(data.CIState).SetVerdict(res.Verdict).
			SetBlockingCount(res.BlockingCount()).SetResult(res).SetAgentRunID(e.lastRunID(ctx, tx, t)).
			SetCreatedAt(e.now()).Exec(ctx)
		if err != nil {
			return err
		}
		to, mut := e.afterReview(t, res)
		return e.move(ctx, tx, t, to, mut)
	})
}

// afterReview applies spec §4.9: pass waits for merge approval, fail fixes or asks, uncertain blocks.
func (e *Engine) afterReview(t *ent.Task, res types.ReviewResult) (string, func(*ent.TaskUpdate)) {
	w := e.cfg.Workflow
	switch {
	case res.Verdict == "uncertain":
		return Blocked, nil
	case res.Verdict == "pass" && res.BlockingCount() == 0:
		return AwaitingMerge, func(u *ent.TaskUpdate) { u.SetLastError("") }
	case w.AutoFix && t.FixCount < w.MaxFixAttempts && t.ReviewRounds < w.MaxReviewRounds:
		return Fixing, func(u *ent.TaskUpdate) { u.AddFixCount(1).SetLastError("") }
	}
	return AwaitingDecision, func(u *ent.TaskUpdate) { u.SetWaitReason(waitReviewFailed).SetLastError("") }
}

func (e *Engine) lastRunID(ctx context.Context, tx *ent.Tx, t *ent.Task) int {
	run, err := tx.AgentRun.Query().Where(agentrun.TaskID(t.ID), agentrun.Role(agent.RoleReview)).
		Order(ent.Desc(agentrun.FieldID)).First(ctx)
	if err != nil {
		return 0
	}
	return run.ID
}

func (e *Engine) reviewInput(ctx context.Context, t *ent.Task) (reviewData, error) {
	w, err := e.writeInput(ctx, t)
	if err != nil {
		return reviewData{}, err
	}
	diff, err := gitx.Diff(ctx, t.WorktreePath, e.repo(t).BaseBranch)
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
	if state == github.CINone {
		state = ciNone
	}
	return reviewData{writeData: w, HeadSHA: t.HeadSha, CIState: state, Diff: diff}, nil
}

// watchHead invalidates the merge approval wait when the PR head moves or the PR is closed.
func (e *Engine) watchHead(ctx context.Context, t *ent.Task) error {
	pr, err := e.gh.GetPR(ctx, t.Repo, deref(t.PrNumber))
	if err != nil {
		return err
	}
	switch {
	case pr.GetMerged() || pr.GetState() == "closed":
		return e.commit(ctx, t, Manual, nil)
	case pr.GetHead().GetSHA() != t.HeadSha:
		return e.commit(ctx, t, CIPending, func(u *ent.TaskUpdate) {
			u.SetHeadSha(pr.GetHead().GetSHA()).SetPushedAt(e.now())
		})
	}
	return e.reschedule(ctx, t, e.cfg.Workflow.CIPollInterval)
}

func (e *Engine) merge(ctx context.Context, t *ent.Task) error {
	pr, err := e.gh.GetPR(ctx, t.Repo, deref(t.PrNumber))
	if err != nil {
		return err
	}
	if pr.GetMerged() {
		return e.commit(ctx, t, Closing, func(u *ent.TaskUpdate) { u.SetMergeSha(pr.GetMergeCommitSHA()) })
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
		return e.commit(ctx, t, AwaitingDecision, func(u *ent.TaskUpdate) { u.SetWaitReason(waitMergeBlocked).SetLastError(reason) })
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
		return e.commit(ctx, t, Reviewing, func(u *ent.TaskUpdate) { u.AddReviewRounds(1) })
	case http.StatusMethodNotAllowed:
		return e.commit(ctx, t, AwaitingDecision, func(u *ent.TaskUpdate) { u.SetWaitReason(waitMergeBlocked).SetLastError(err.Error()) })
	}
	if err != nil {
		return err
	}
	return e.commit(ctx, t, Closing, func(u *ent.TaskUpdate) { u.SetMergeSha(sha) })
}

// mergeBlocker checks the stored merge conditions (spec §4.12); "" means mergeable.
func (e *Engine) mergeBlocker(ctx context.Context, t *ent.Task) (string, error) {
	rv, err := e.db.Review.Query().Where(review.TaskID(t.ID)).Order(ent.Desc(review.FieldRound)).First(ctx)
	if ent.IsNotFound(err) {
		return "没有 Review 记录", nil
	}
	if err != nil {
		return "", err
	}
	ap, err := e.db.Approval.Query().Where(approval.TaskID(t.ID), approval.Action(actApproveMerge)).
		Order(ent.Desc(approval.FieldID)).First(ctx)
	if ent.IsNotFound(err) {
		return "没有合并审批", nil
	}
	if err != nil {
		return "", err
	}
	switch {
	case t.ApprovedReqVersion == nil || rv.ReqVersion != *t.ApprovedReqVersion:
		return "Review 针对的不是已批准的需求版本", nil
	case rv.Verdict != "pass" || rv.BlockingCount > 0:
		return "最新 Review 未通过", nil
	case rv.CiState != github.CISuccess && rv.CiState != ciNone:
		return "最新 Review 时 CI 未通过", nil
	case rv.HeadSha != t.HeadSha || ap.HeadSha != t.HeadSha:
		return "Review 或合并审批针对的不是当前提交", nil
	}
	return "", nil
}

func (e *Engine) close(ctx context.Context, t *ent.Task) error {
	is, err := e.gh.GetIssue(ctx, t.Repo, t.IssueNumber)
	if err != nil {
		return err
	}
	if is.GetState() == "open" {
		if err := e.gh.CloseIssue(ctx, t.Repo, t.IssueNumber); err != nil {
			return err
		}
	}
	if e.repo(t).Clean == "immediate" {
		if err := e.clean(ctx, t, true); err != nil {
			return err
		}
	}
	return e.tx(ctx, func(tx *ent.Tx) error {
		if err := e.comment(ctx, tx, t, "merged", fmt.Sprintf("已合并 PR #%d。", deref(t.PrNumber))); err != nil {
			return err
		}
		return e.move(ctx, tx, t, Completed, nil)
	})
}

// watchManual waits until the owner merges or closes the PR by hand.
func (e *Engine) watchManual(ctx context.Context, t *ent.Task) error {
	if t.PrNumber == nil {
		return e.commit(ctx, t, Completed, nil)
	}
	pr, err := e.gh.GetPR(ctx, t.Repo, *t.PrNumber)
	if err != nil {
		return err
	}
	if !pr.GetMerged() && pr.GetState() != "closed" {
		return e.reschedule(ctx, t, e.cfg.Workflow.CIPollInterval)
	}
	if e.repo(t).Clean == "immediate" {
		if err := e.clean(ctx, t, pr.GetMerged()); err != nil {
			return err
		}
	}
	return e.commit(ctx, t, Completed, nil)
}

// cleanup removes worktrees of finished tasks older than their repository's retain_days.
func (e *Engine) cleanup(ctx context.Context) {
	done, err := e.db.Task.Query().Where(
		task.StateIn(append([]string{Failed}, terminal...)...), task.WorktreePathNEQ(""),
		task.WorkspaceCleanedAtIsNil(), task.FinishedAtNotNil()).All(ctx)
	if err != nil {
		slog.Error("query cleanup", "err", err)
		return
	}
	for _, t := range done {
		r, ok := e.cfg.Repo(t.Repo)
		if !ok || r.Clean == "none" || e.now().Sub(*t.FinishedAt) < time.Duration(r.RetainDays)*24*time.Hour {
			continue
		}
		if err := e.clean(ctx, t, r.Clean == "retain" && t.MergeSha != ""); err != nil {
			slog.Error("clean workspace", "task", t.ID, "err", err)
		}
	}
}

// clean deletes the worktree and local branch, and the remote branch when deleteRemote.
func (e *Engine) clean(ctx context.Context, t *ent.Task, deleteRemote bool) error {
	if err := gitx.RemoveWorktree(ctx, e.repo(t).LocalPath, t.WorktreePath, t.Branch); err != nil {
		return err
	}
	if deleteRemote {
		if err := e.gh.DeleteBranch(ctx, t.Repo, t.Branch); err != nil {
			return err
		}
	}
	return e.db.Task.UpdateOneID(t.ID).SetWorkspaceCleanedAt(e.now()).Exec(ctx)
}

