package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dev_orchestrator/internal/agent"
	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/agentrun"
	"dev_orchestrator/internal/ent/issue"
	"dev_orchestrator/internal/ent/requirement"
	"dev_orchestrator/internal/ent/review"
	"dev_orchestrator/internal/gitx"
	"dev_orchestrator/internal/prompts"
	"dev_orchestrator/internal/types"
)

type writeData struct {
	Repo        string
	Issue       *ent.Issue
	IssueText   string
	Version     int
	Analysis    types.IssueAnalysis
	TestCommand string
	Protected   string
	LastError   string
	Resumed     bool
	Problems    string
}

func (e *Engine) develop(ctx context.Context, t *ent.Task) error {
	return e.write(ctx, t, agent.RoleDevelopment, "development.md", "")
}

func (e *Engine) fix(ctx context.Context, t *ent.Task) error {
	problems, err := e.problems(ctx, t)
	if err != nil {
		return err
	}
	return e.write(ctx, t, agent.RoleFix, "fix.md", problems)
}

// problems are the latest review findings on the current head plus the last failure.
func (e *Engine) problems(ctx context.Context, t *ent.Task) (string, error) {
	var parts []string
	rv, err := e.db.Review.Query().Where(review.TaskID(t.ID), review.HeadSha(t.HeadSha)).
		Order(ent.Desc(review.FieldRound)).First(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return "", err
	}
	if rv != nil && (rv.Verdict != "pass" || rv.BlockingCount > 0) {
		raw, _ := json.MarshalIndent(rv.Result, "", "  ")
		parts = append(parts, "Review 结果：\n"+string(raw))
	}
	if t.LastError != "" {
		parts = append(parts, "失败信息：\n"+t.LastError)
	}
	return strings.Join(parts, "\n\n"), nil
}

// write runs the development or fix agent in the task worktree.
func (e *Engine) write(ctx context.Context, t *ent.Task, role, tmpl, problems string) error {
	resumed, err := e.ensureWorktree(ctx, t)
	if err != nil {
		return err
	}
	data, err := e.writeInput(ctx, t)
	if err != nil {
		return err
	}
	data.Resumed, data.Problems = resumed, problems
	prompt, err := prompts.Render(tmpl, data)
	if err != nil {
		return err
	}
	out, quota, err := e.runAgent(ctx, t, role, prompt, "agent_result.json")
	if quota {
		return e.commit(ctx, t, QuotaPaused, func(u *ent.TaskUpdate) { u.SetResumeState(t.State) })
	}
	if err != nil {
		return err
	}
	var res types.AgentResult
	if err := strictJSON(out, &res); err != nil {
		return fmt.Errorf("parse agent result: %w", err)
	}
	if err := res.Validate(); err != nil {
		return fmt.Errorf("invalid agent result: %w", err)
	}
	if res.Status == "blocked" {
		return e.commit(ctx, t, AwaitingDecision, func(u *ent.TaskUpdate) {
			u.SetWaitReason(waitAgentBlocked).SetLastError(res.BlockedReason)
		})
	}
	return e.commit(ctx, t, Verifying, func(u *ent.TaskUpdate) { u.SetLastWriter(role) })
}

// ensureWorktree creates or reuses the task worktree; it reports whether it already existed.
func (e *Engine) ensureWorktree(ctx context.Context, t *ent.Task) (bool, error) {
	r := e.repo(t)
	branch := fmt.Sprintf("ai/issue-%d", t.IssueNumber)
	wt := filepath.Join(r.WorktreePath, fmt.Sprintf("issue-%d", t.IssueNumber))
	_, statErr := os.Stat(wt)
	if err := gitx.EnsureWorktree(ctx, r.LocalPath, wt, branch, r.BaseBranch); err != nil {
		return false, err
	}
	if t.Branch == branch && t.WorktreePath == wt {
		return statErr == nil, nil
	}
	err := e.db.Task.UpdateOneID(t.ID).SetBranch(branch).SetWorktreePath(wt).ClearWorkspaceCleanedAt().Exec(ctx)
	t.Branch, t.WorktreePath = branch, wt
	return statErr == nil, err
}

func (e *Engine) writeInput(ctx context.Context, t *ent.Task) (writeData, error) {
	r := e.repo(t)
	is, err := e.db.Issue.Query().Where(issue.Repo(t.Repo), issue.Number(t.IssueNumber)).Only(ctx)
	if err != nil {
		return writeData{}, err
	}
	req, err := e.approvedRequirement(ctx, t)
	if err != nil {
		return writeData{}, err
	}
	return writeData{
		Repo: t.Repo, Issue: is, IssueText: issueText(is), Version: req.Version, Analysis: req.Analysis,
		TestCommand: r.TestCommand, Protected: strings.Join(e.protected(t), ", "), LastError: t.LastError,
	}, nil
}

func (e *Engine) approvedRequirement(ctx context.Context, t *ent.Task) (*ent.Requirement, error) {
	if t.ApprovedReqVersion == nil {
		return nil, fmt.Errorf("task %d has no approved requirement", t.ID)
	}
	return e.db.Requirement.Query().
		Where(requirement.TaskID(t.ID), requirement.Version(*t.ApprovedReqVersion)).Only(ctx)
}

func (e *Engine) protected(t *ent.Task) []string {
	return append(append([]string{}, e.cfg.Workflow.DefaultProtectedPaths...), e.repo(t).ProtectedPaths...)
}

// runAgent executes one agent run and records it; quota reports an exhausted subscription.
func (e *Engine) runAgent(ctx context.Context, t *ent.Task, role, prompt, schema string) (json.RawMessage, bool, error) {
	provider, timeout := e.roleConfig(role)
	run, err := e.db.AgentRun.Create().SetTaskID(t.ID).SetRole(role).SetAgent(provider.Type).
		SetStatus("running").SetLogPath("").SetStartedAt(e.now()).Save(ctx)
	if err != nil {
		return nil, false, err
	}
	logPath := filepath.Join(e.cfg.DataDir(), "logs", fmt.Sprintf("task-%d", t.ID), fmt.Sprintf("run-%d.log", run.ID))
	res, runErr := agent.Run(ctx, agent.Request{
		Provider: provider, Role: role, Dir: t.WorktreePath, Prompt: prompt,
		Schema: prompts.Schema(schema), LogPath: logPath, Timeout: timeout, ConfigPath: e.cfg.Path,
	})
	u := run.Update().SetLogPath(logPath).SetFinishedAt(e.now())
	switch {
	case res.Quota:
		u.SetStatus("quota").SetError(errText(runErr))
	case ctx.Err() != nil:
		u.SetStatus("interrupted").SetError(errText(runErr))
	case runErr != nil:
		u.SetStatus("failed").SetError(errText(runErr))
	default:
		u.SetStatus("succeeded").SetResult(string(res.Output))
	}
	// Record with a fresh context: the step context may already be cancelled.
	if err := u.Exec(context.WithoutCancel(ctx)); err != nil {
		return nil, false, err
	}
	return res.Output, res.Quota, runErr
}

func (e *Engine) roleConfig(role string) (config.AgentProvider, time.Duration) {
	a := e.cfg.Agents
	switch role {
	case agent.RoleReview:
		return a.Providers[a.Roles.Review], a.Timeouts.Review
	case agent.RoleFix:
		return a.Providers[a.Roles.Fix], a.Timeouts.Fix
	}
	return a.Providers[a.Roles.Development], a.Timeouts.Development
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// lastSummary is the latest successful development/fix agent summary, for the PR body.
func (e *Engine) lastSummary(ctx context.Context, t *ent.Task) string {
	run, err := e.db.AgentRun.Query().
		Where(agentrun.TaskID(t.ID), agentrun.RoleIn(agent.RoleDevelopment, agent.RoleFix), agentrun.Status("succeeded")).
		Order(ent.Desc(agentrun.FieldID)).First(ctx)
	if err != nil || run.Result == nil {
		return ""
	}
	var res types.AgentResult
	if err := json.Unmarshal([]byte(*run.Result), &res); err != nil {
		return ""
	}
	return res.Summary
}
