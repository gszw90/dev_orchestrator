package biz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dev_orchestrator/internal/ai/agent"
	"dev_orchestrator/internal/ai/prompts"
	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/enum"
	"dev_orchestrator/internal/platform/git"
	"dev_orchestrator/internal/repo"
)

type writeData struct {
	Repo        string
	Issue       *dto.Issue
	IssueText   string
	Version     int
	Analysis    dto.IssueAnalysis
	TestCommand string
	Protected   string
	LastError   string
	Resumed     bool
	Problems    string
}

func (e *Engine) develop(ctx context.Context, t *dto.Task) error {
	return e.write(ctx, t, enum.RoleDevelopment, "development.md", "")
}

func (e *Engine) fix(ctx context.Context, t *dto.Task) error {
	problems, err := e.problems(ctx, t)
	if err != nil {
		return err
	}
	return e.write(ctx, t, enum.RoleFix, "fix.md", problems)
}

// problems are the latest review findings on the current head plus the last failure.
func (e *Engine) problems(ctx context.Context, t *dto.Task) (string, error) {
	var parts []string
	rv, err := e.db.LatestReview(ctx, t.ID, t.HeadSha)
	if err != nil && !errors.Is(err, repo.ErrNotFound) {
		return "", err
	}
	if rv != nil && (rv.Verdict != enum.VerdictPass || rv.BlockingCount > 0) {
		raw, _ := json.MarshalIndent(rv.Result, "", "  ")
		parts = append(parts, "Review 结果：\n"+string(raw))
	}
	if t.LastError != "" {
		parts = append(parts, "失败信息：\n"+t.LastError)
	}
	return strings.Join(parts, "\n\n"), nil
}

// write runs the development or fix agent in the task worktree.
func (e *Engine) write(ctx context.Context, t *dto.Task, role enum.AgentRole, tmpl, problems string) error {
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
		return e.move(ctx, t, enum.TaskQuotaPaused, func(p *dto.TaskPatch) { p.ResumeState = new(t.State) })
	}
	if err != nil {
		return err
	}
	var res dto.AgentResult
	if err := strictJSON(out, &res); err != nil {
		return fmt.Errorf("parse agent result: %w", err)
	}
	if err := res.Validate(); err != nil {
		return fmt.Errorf("invalid agent result: %w", err)
	}
	if res.Status == enum.ResultBlocked {
		return e.move(ctx, t, enum.TaskAwaitingDecision, func(p *dto.TaskPatch) {
			p.WaitReason = new(enum.WaitAgentBlocked)
			p.LastError = new(res.BlockedReason)
		})
	}
	return e.move(ctx, t, enum.TaskVerifying, func(p *dto.TaskPatch) { p.LastWriter = new(role) })
}

// ensureWorktree creates or reuses the task worktree; it reports whether it already existed.
func (e *Engine) ensureWorktree(ctx context.Context, t *dto.Task) (bool, error) {
	r := e.repo(t)
	branch := fmt.Sprintf("ai/issue-%d", t.IssueNumber)
	wt := filepath.Join(r.WorktreePath, fmt.Sprintf("issue-%d", t.IssueNumber))
	_, statErr := os.Stat(wt)
	if err := git.EnsureWorktree(ctx, r.LocalPath, wt, branch, r.BaseBranch); err != nil {
		return false, err
	}
	if t.Branch == branch && t.WorktreePath == wt {
		return statErr == nil, nil
	}
	_, err := e.db.UpdateTask(ctx, t.ID, "", 0, dto.TaskPatch{
		Branch: new(branch), WorktreePath: new(wt), ClearWorkspaceCleanedAt: true,
	})
	t.Branch, t.WorktreePath = branch, wt
	return statErr == nil, err
}

func (e *Engine) writeInput(ctx context.Context, t *dto.Task) (writeData, error) {
	r := e.repo(t)
	is, err := e.db.Issue(ctx, t.Repo, t.IssueNumber)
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

func (e *Engine) approvedRequirement(ctx context.Context, t *dto.Task) (*dto.Requirement, error) {
	if t.ApprovedReqVersion == nil {
		return nil, fmt.Errorf("task %d has no approved requirement", t.ID)
	}
	return e.db.Requirement(ctx, t.ID, *t.ApprovedReqVersion)
}

func (e *Engine) protected(t *dto.Task) []string {
	return append(append([]string{}, e.cfg.Workflow.DefaultProtectedPaths...), e.repo(t).ProtectedPaths...)
}

// runAgent executes one agent run and records it; quota reports an exhausted subscription.
func (e *Engine) runAgent(ctx context.Context, t *dto.Task, role enum.AgentRole, prompt, schema string) (json.RawMessage, bool, error) {
	provider, timeout := e.roleConfig(role)
	schemaJSON, err := prompts.Schema(schema)
	if err != nil {
		return nil, false, err
	}
	id, err := e.db.CreateAgentRun(ctx, dto.AgentRun{TaskID: t.ID, Role: role, Agent: provider.Type,
		Status: enum.RunRunning, StartedAt: e.now()})
	if err != nil {
		return nil, false, err
	}
	logPath := filepath.Join(e.cfg.DataDir(), "logs", fmt.Sprintf("task-%d", t.ID), fmt.Sprintf("run-%d.log", id))
	res, runErr := agent.Run(ctx, agent.Request{
		Provider: provider, Role: role, Dir: t.WorktreePath, Prompt: prompt,
		Schema: schemaJSON, LogPath: logPath, Timeout: timeout, ConfigPath: e.cfg.Path,
	})
	run := dto.AgentRun{ID: id, LogPath: logPath, FinishedAt: new(e.now()), Error: errText(runErr)}
	switch {
	case res.Quota:
		run.Status = enum.RunQuota
	case ctx.Err() != nil:
		run.Status = enum.RunInterrupted
	case runErr != nil:
		run.Status = enum.RunFailed
	default:
		run.Status, run.Result = enum.RunSucceeded, new(string(res.Output))
	}
	// Record with a fresh context: the step context may already be cancelled.
	if err := e.db.FinishAgentRun(context.WithoutCancel(ctx), run); err != nil {
		return nil, false, err
	}
	return res.Output, res.Quota, runErr
}

func (e *Engine) roleConfig(role enum.AgentRole) (config.AgentProvider, time.Duration) {
	a := e.cfg.Agents
	switch role {
	case enum.RoleReview:
		return a.Providers[a.Roles.Review], a.Timeouts.Review
	case enum.RoleFix:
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
func (e *Engine) lastSummary(ctx context.Context, t *dto.Task) string {
	run, err := e.db.LatestAgentRun(ctx, t.ID, enum.RunSucceeded, enum.RoleDevelopment, enum.RoleFix)
	if err != nil || run.Result == nil {
		return ""
	}
	var res dto.AgentResult
	if err := json.Unmarshal([]byte(*run.Result), &res); err != nil {
		return ""
	}
	return res.Summary
}
