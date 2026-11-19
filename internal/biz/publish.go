package biz

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"dev_orchestrator/internal/ai/agent"
	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/issue"
	"dev_orchestrator/internal/platform/git"
	"dev_orchestrator/internal/platform/github"
)

// errSecret is a verification failure that must not be retried by the agent.
var errSecret = errors.New("改动中包含配置里的密钥")

func (e *Engine) verify(ctx context.Context, t *ent.Task) error {
	reason, err := e.check(ctx, t)
	if err != nil {
		return err
	}
	switch {
	case reason == "":
		return e.commit(ctx, t, Publishing, nil)
	case reason == errSecret.Error():
		return e.commit(ctx, t, AwaitingDecision, func(u *ent.TaskUpdate) {
			u.SetWaitReason(waitSecretLeak).SetLastError(reason)
		})
	case t.VerifyRetries < e.cfg.Workflow.MaxVerifyRetries:
		back := Developing
		if t.LastWriter == agent.RoleFix {
			back = Fixing
		}
		return e.commit(ctx, t, back, func(u *ent.TaskUpdate) { u.AddVerifyRetries(1).SetLastError(reason) })
	}
	return e.commit(ctx, t, AwaitingDecision, func(u *ent.TaskUpdate) {
		u.SetWaitReason(waitVerifyFailed).SetLastError(reason)
	})
}

// check returns the first failed verification as a reason, or "" when all pass.
func (e *Engine) check(ctx context.Context, t *ent.Task) (string, error) {
	r := e.repo(t)
	files, err := git.ChangedFiles(ctx, t.WorktreePath, r.BaseBranch)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "没有任何代码改动", nil
	}
	for _, f := range files {
		if git.Protected(f, e.protected(t)) {
			return "修改了受保护文件：" + f, nil
		}
	}
	if leaked(t.WorktreePath, files, e.cfg.Secrets()) {
		return errSecret.Error(), nil
	}
	if r.TestCommand == "" {
		return "", nil
	}
	testCtx, cancel := context.WithTimeout(ctx, e.cfg.Workflow.TestTimeout)
	defer cancel()
	if ok, out := git.RunTest(testCtx, t.WorktreePath, r.TestCommand, agent.ScrubEnv(os.Environ())); !ok {
		return "测试未通过：" + r.TestCommand + "\n" + out, nil
	}
	return "", nil
}

func leaked(dir string, files, secrets []string) bool {
	for _, f := range files {
		content, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			continue // deleted files cannot leak
		}
		for _, s := range secrets {
			if strings.Contains(string(content), s) {
				return true
			}
		}
	}
	return false
}

func (e *Engine) publish(ctx context.Context, t *ent.Task) error {
	r := e.repo(t)
	req, err := e.approvedRequirement(ctx, t)
	if err != nil {
		return err
	}
	head, err := e.commitWork(ctx, t, req)
	if err != nil {
		return err
	}
	moved, err := e.push(ctx, t, r.LocalPath, head)
	if err != nil {
		return err
	}
	if moved {
		return e.commit(ctx, t, AwaitingDecision, func(u *ent.TaskUpdate) {
			u.SetWaitReason(waitBranchMoved).SetLastError("远端分支 " + t.Branch + " 有不属于本任务的提交")
		})
	}
	pr, created, err := e.ensurePR(ctx, t, r.BaseBranch, prBody(t, req, e.lastSummary(ctx, t), r.TestCommand))
	if err != nil {
		return err
	}
	return e.tx(ctx, func(tx *ent.Tx) error {
		if created {
			if err := e.comment(ctx, tx, t, "pr_created", fmt.Sprintf("已创建 PR #%d。", pr)); err != nil {
				return err
			}
		}
		return e.move(ctx, tx, t, CIPending, func(u *ent.TaskUpdate) {
			u.SetPrNumber(pr).SetHeadSha(head).SetVerifyRetries(0).SetLastError("")
			if head != t.HeadSha {
				u.SetPushedAt(e.now())
			}
		})
	})
}

// commitWork commits pending agent changes and returns the new HEAD.
func (e *Engine) commitWork(ctx context.Context, t *ent.Task, req *ent.Requirement) (string, error) {
	is, err := e.db.Issue.Query().Where(issue.Repo(t.Repo), issue.Number(t.IssueNumber)).Only(ctx)
	if err != nil {
		return "", err
	}
	kind := "feat"
	if req.Analysis.Category == "bug" {
		kind = "fix"
	}
	if err := git.CommitAll(ctx, t.WorktreePath, fmt.Sprintf("%s: %s (#%d)", kind, is.Title, t.IssueNumber)); err != nil {
		return "", err
	}
	return git.Head(ctx, t.WorktreePath)
}

// push publishes head unless the remote already has it; moved means someone else pushed to the branch.
func (e *Engine) push(ctx context.Context, t *ent.Task, local, head string) (bool, error) {
	remote, err := git.RemoteSHA(ctx, local, t.Branch)
	if err != nil || remote == head {
		return false, err
	}
	if remote != "" {
		ok, err := git.Contains(ctx, t.WorktreePath, t.Branch, remote)
		if err != nil || !ok {
			return !ok, err
		}
	}
	return false, git.Push(ctx, local, t.WorktreePath, t.Branch, remote)
}

// ensurePR finds the branch PR or creates a draft one; created is true on first creation.
func (e *Engine) ensurePR(ctx context.Context, t *ent.Task, base, body string) (int, bool, error) {
	pr, err := e.gh.FindPR(ctx, t.Repo, t.Branch)
	if err != nil {
		return 0, false, err
	}
	if pr != nil {
		return pr.GetNumber(), false, nil
	}
	is, err := e.db.Issue.Query().Where(issue.Repo(t.Repo), issue.Number(t.IssueNumber)).Only(ctx)
	if err != nil {
		return 0, false, err
	}
	pr, err = e.gh.CreateDraftPR(ctx, t.Repo, fmt.Sprintf("%s (#%d)", is.Title, t.IssueNumber), body, t.Branch, base)
	if err != nil {
		return 0, false, err
	}
	return pr.GetNumber(), true, nil
}

func prBody(t *ent.Task, req *ent.Requirement, summary, testCommand string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Closes #%d\n\n## 需求（v%d）\n%s\n\n## 验收标准\n", t.IssueNumber, req.Version, req.Analysis.Requirement)
	for _, c := range req.Analysis.AcceptanceCriteria {
		fmt.Fprintf(&b, "- [ ] %s\n", c)
	}
	fmt.Fprintf(&b, "\n## 变更说明\n%s\n\n## 测试\n", summary)
	if testCommand == "" {
		b.WriteString("未配置测试命令：skipped\n")
	} else {
		fmt.Fprintf(&b, "`%s`：passed\n", testCommand)
	}
	fmt.Fprintf(&b, "\n%stask=%d -->\n", markerPrefix, t.ID)
	return b.String()
}

func (e *Engine) checkCI(ctx context.Context, t *ent.Task) error {
	state, detail, err := e.gh.CIState(ctx, t.Repo, t.HeadSha)
	if err != nil {
		return err
	}
	if state == github.CINone && t.PushedAt != nil && e.now().Sub(*t.PushedAt) > e.cfg.Workflow.CIAbsentGrace {
		state = ciNone
	}
	switch state {
	case github.CISuccess, ciNone:
		return e.commit(ctx, t, Reviewing, func(u *ent.TaskUpdate) { u.AddReviewRounds(1) })
	case github.CIFailure:
		if e.cfg.Workflow.AutoFix && t.FixCount < e.cfg.Workflow.MaxFixAttempts {
			return e.commit(ctx, t, Fixing, func(u *ent.TaskUpdate) { u.AddFixCount(1).SetLastError("CI 失败：\n" + detail) })
		}
		return e.commit(ctx, t, AwaitingDecision, func(u *ent.TaskUpdate) {
			u.SetWaitReason(waitCIFailed).SetLastError("CI 失败：\n" + detail)
		})
	}
	return e.reschedule(ctx, t, e.cfg.Workflow.CIPollInterval)
}

// ciNone marks a repository without CI once the grace period has passed.
const ciNone = "no_ci"
