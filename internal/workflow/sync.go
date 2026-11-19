package workflow

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	gh "github.com/google/go-github/v93/github"

	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/issue"
	"dev_orchestrator/internal/ent/synccursor"
	"dev_orchestrator/internal/ent/task"
	"dev_orchestrator/internal/types"
)

// noAutoCancel states already hand control to GitHub or the owner.
var noAutoCancel = []string{Merging, Closing, Manual}

func (e *Engine) syncAll(ctx context.Context) {
	for _, r := range e.cfg.Repositories {
		if err := e.syncRepo(ctx, r); err != nil {
			slog.Error("sync issues", "repo", r.GitHub, "err", err)
		}
	}
}

func (e *Engine) syncRepo(ctx context.Context, r config.Repo) error {
	cur, err := e.db.SyncCursor.Query().Where(synccursor.Repo(r.GitHub)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	var since *time.Time
	if cur != nil {
		since = &cur.IssuesSince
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
	return e.db.SyncCursor.Create().SetRepo(r.GitHub).SetIssuesSince(*since).
		OnConflictColumns(synccursor.FieldRepo).UpdateIssuesSince().Exec(ctx)
}

func (e *Engine) syncIssue(ctx context.Context, repo string, is *gh.Issue) error {
	comments, err := e.comments(ctx, repo, is)
	if err != nil {
		return err
	}
	var labels []string
	for _, l := range is.Labels {
		labels = append(labels, l.GetName())
	}
	now := e.now()
	return e.tx(ctx, func(tx *ent.Tx) error {
		err := tx.Issue.Create().SetRepo(repo).SetNumber(is.GetNumber()).SetTitle(is.GetTitle()).
			SetBody(is.GetBody()).SetAuthor(is.GetUser().GetLogin()).SetState(is.GetState()).
			SetLabels(labels).SetComments(comments).SetHTMLURL(is.GetHTMLURL()).
			SetGhUpdatedAt(is.GetUpdatedAt().Time).SetSyncedAt(now).
			OnConflictColumns(issue.FieldRepo, issue.FieldNumber).UpdateNewValues().Exec(ctx)
		if err != nil {
			return err
		}
		admitted := is.GetState() == "open" && slices.Contains(labels, e.cfg.Workflow.AdmissionLabel)
		return e.admit(ctx, tx, repo, is.GetNumber(), admitted, is.GetState())
	})
}

// comments refetches comments only when the issue changed since the last sync.
func (e *Engine) comments(ctx context.Context, repo string, is *gh.Issue) ([]types.Comment, error) {
	old, err := e.db.Issue.Query().Where(issue.Repo(repo), issue.Number(is.GetNumber())).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if old != nil && old.GhUpdatedAt.Equal(is.GetUpdatedAt().Time) {
		return old.Comments, nil
	}
	if is.GetComments() == 0 {
		return []types.Comment{}, nil
	}
	list, err := e.gh.ListComments(ctx, repo, is.GetNumber())
	if err != nil {
		return nil, err
	}
	out := make([]types.Comment, 0, len(list))
	for _, c := range list {
		out = append(out, types.Comment{Author: c.GetUser().GetLogin(), Body: c.GetBody(), CreatedAt: c.GetCreatedAt().Time})
	}
	return out, nil
}

// admit creates the first task of an admitted issue, or cancels the active one when admission is lost.
func (e *Engine) admit(ctx context.Context, tx *ent.Tx, repo string, number int, admitted bool, state string) error {
	tasks, err := tx.Task.Query().Where(task.Repo(repo), task.IssueNumber(number)).All(ctx)
	if err != nil {
		return err
	}
	if admitted {
		if len(tasks) > 0 {
			return nil // reopening a finished issue needs the owner's "reopen" click
		}
		return e.createTask(ctx, tx, repo, number)
	}
	for _, t := range tasks {
		if slices.Contains(terminal, t.State) || slices.Contains(noAutoCancel, t.State) {
			continue
		}
		reason := "准入标签已移除"
		if state == "closed" {
			reason = "Issue 已关闭"
		}
		if err := e.move(ctx, tx, t, Cancelled, func(u *ent.TaskUpdate) { u.SetLastError(reason) }); err != nil {
			return err
		}
		e.cancelRun(t.ID)
	}
	return nil
}

func (e *Engine) createTask(ctx context.Context, tx *ent.Tx, repo string, number int) error {
	now := e.now()
	err := tx.Task.Create().SetRepo(repo).SetIssueNumber(number).SetState(Analyzing).
		SetNextRunAt(now).SetCreatedAt(now).SetUpdatedAt(now).Exec(ctx)
	if ent.IsConstraintError(err) {
		return nil // an active task already exists
	}
	return err
}
