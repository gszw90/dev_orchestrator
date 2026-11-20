package biz

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	gh "github.com/google/go-github/v93/github"

	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/enum"
	"dev_orchestrator/internal/repo"
)

// noAutoCancel states already hand control to GitHub or the owner.
var noAutoCancel = []enum.TaskState{enum.TaskMerging, enum.TaskClosing, enum.TaskManual}

func (e *Engine) syncAll(ctx context.Context) {
	for _, r := range e.cfg.Repositories {
		if err := e.syncRepo(ctx, r); err != nil {
			slog.Error("sync issues", "repo", r.GitHub, "err", err)
		}
	}
}

func (e *Engine) syncRepo(ctx context.Context, r config.Repo) error {
	since, err := e.db.IssuesSince(ctx, r.GitHub)
	if err != nil {
		return err
	}
	issues, err := e.gh.ListIssues(ctx, r.GitHub, since)
	if err != nil {
		return err
	}
	for _, is := range issues {
		if err := e.syncIssue(ctx, r.GitHub, is); err != nil {
			return fmt.Errorf("sync %s#%d: %w", r.GitHub, is.GetNumber(), err)
		}
		// since is inclusive; re-processing the boundary issue is harmless.
		if since == nil || is.GetUpdatedAt().After(*since) {
			since = new(is.GetUpdatedAt().Time)
		}
	}
	if since == nil {
		return nil
	}
	return e.db.SetIssuesSince(ctx, r.GitHub, *since)
}

func (e *Engine) syncIssue(ctx context.Context, name string, is *gh.Issue) error {
	comments, err := e.comments(ctx, name, is)
	if err != nil {
		return err
	}
	var labels []string
	for _, l := range is.Labels {
		labels = append(labels, l.GetName())
	}
	now := e.now()
	return e.db.Tx(ctx, func(ctx context.Context) error {
		err := e.db.SaveIssue(ctx, dto.Issue{
			Repo: name, Number: is.GetNumber(), Title: is.GetTitle(), Body: is.GetBody(),
			Author: is.GetUser().GetLogin(), State: enum.IssueState(is.GetState()), Labels: labels, Comments: comments,
			HTMLURL: is.GetHTMLURL(), GhUpdatedAt: is.GetUpdatedAt().Time, SyncedAt: now,
		})
		if err != nil {
			return err
		}
		admitted := enum.IssueState(is.GetState()) == enum.IssueOpen && slices.Contains(labels, e.cfg.Workflow.AdmissionLabel)
		return e.admit(ctx, name, is.GetNumber(), admitted, enum.IssueState(is.GetState()))
	})
}

// comments refetches comments only when the issue changed since the last sync.
func (e *Engine) comments(ctx context.Context, name string, is *gh.Issue) ([]dto.Comment, error) {
	old, err := e.db.Issue(ctx, name, is.GetNumber())
	if err != nil && !errors.Is(err, repo.ErrNotFound) {
		return nil, err
	}
	if old != nil && old.GhUpdatedAt.Equal(is.GetUpdatedAt().Time) {
		return old.Comments, nil
	}
	if is.GetComments() == 0 {
		return []dto.Comment{}, nil
	}
	list, err := e.gh.ListComments(ctx, name, is.GetNumber())
	if err != nil {
		return nil, err
	}
	out := make([]dto.Comment, 0, len(list))
	for _, c := range list {
		out = append(out, dto.Comment{Author: c.GetUser().GetLogin(), Body: c.GetBody(), CreatedAt: c.GetCreatedAt().Time})
	}
	return out, nil
}

// admit creates the first task of an admitted issue, or cancels the active one when admission is lost.
func (e *Engine) admit(ctx context.Context, name string, number int, admitted bool, state enum.IssueState) error {
	tasks, err := e.db.IssueTasks(ctx, name, number)
	if err != nil {
		return err
	}
	if admitted {
		if len(tasks) > 0 {
			return nil // reopening a finished issue needs the owner's "reopen" click
		}
		return e.createTask(ctx, name, number)
	}
	for _, t := range tasks {
		if slices.Contains(terminal, t.State) || slices.Contains(noAutoCancel, t.State) {
			continue
		}
		reason := "准入标签已移除"
		if state == enum.IssueClosed {
			reason = "Issue 已关闭"
		}
		if err := e.move(ctx, t, enum.TaskCancelled, func(p *dto.TaskPatch) { p.LastError = new(reason) }); err != nil {
			return err
		}
		e.cancelRun(t.ID)
	}
	return nil
}

func (e *Engine) createTask(ctx context.Context, name string, number int) error {
	err := e.db.CreateTask(ctx, dto.Task{Repo: name, IssueNumber: number, State: enum.TaskAnalyzing, NextRunAt: new(e.now())})
	if errors.Is(err, repo.ErrDuplicate) {
		return nil // an active task already exists
	}
	return err
}
