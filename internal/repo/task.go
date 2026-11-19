package repo

import (
	"context"
	"time"

	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/task"
)

func toTask(t *ent.Task) *dto.Task {
	return &dto.Task{
		ID: t.ID, Repo: t.Repo, IssueNumber: t.IssueNumber, State: t.State, Rev: t.Rev, NextRunAt: t.NextRunAt,
		Attempts: t.Attempts, LastError: t.LastError, ResumeState: t.ResumeState, WaitReason: t.WaitReason,
		ApprovedReqVersion: t.ApprovedReqVersion, Branch: t.Branch, WorktreePath: t.WorktreePath,
		LastWriter: t.LastWriter, PrNumber: t.PrNumber, HeadSha: t.HeadSha, PushedAt: t.PushedAt,
		VerifyRetries: t.VerifyRetries, FixCount: t.FixCount, ReviewRounds: t.ReviewRounds, MergeSha: t.MergeSha,
		WorkspaceCleanedAt: t.WorkspaceCleanedAt, FinishedAt: t.FinishedAt,
	}
}

func toTasks(ts []*ent.Task) []*dto.Task {
	out := make([]*dto.Task, len(ts))
	for i, t := range ts {
		out[i] = toTask(t)
	}
	return out
}

// Task loads one task.
func (r *Repo) Task(ctx context.Context, id int) (*dto.Task, error) {
	t, err := r.client(ctx).Task.Get(ctx, id)
	if err != nil {
		return nil, wrap(err)
	}
	return toTask(t), nil
}

// IssueTasks lists every task of an issue, oldest first.
func (r *Repo) IssueTasks(ctx context.Context, repo string, number int) ([]*dto.Task, error) {
	ts, err := r.client(ctx).Task.Query().Where(task.Repo(repo), task.IssueNumber(number)).
		Order(ent.Asc(task.FieldID)).All(ctx)
	return toTasks(ts), err
}

// DueTasks lists tasks whose next run time has come, earliest first.
func (r *Repo) DueTasks(ctx context.Context, now time.Time, limit int) ([]*dto.Task, error) {
	ts, err := r.client(ctx).Task.Query().Where(task.NextRunAtNotNil(), task.NextRunAtLTE(now)).
		Order(ent.Asc(task.FieldNextRunAt)).Limit(limit).All(ctx)
	return toTasks(ts), err
}

// UncleanedTasks lists finished tasks in states whose worktree still exists.
func (r *Repo) UncleanedTasks(ctx context.Context, states []string) ([]*dto.Task, error) {
	ts, err := r.client(ctx).Task.Query().Where(task.StateIn(states...), task.WorktreePathNEQ(""),
		task.WorkspaceCleanedAtIsNil(), task.FinishedAtNotNil()).All(ctx)
	return toTasks(ts), err
}

// CreateTask inserts a task; ErrDuplicate means the issue already has an active one.
func (r *Repo) CreateTask(ctx context.Context, t dto.Task) error {
	return wrap(r.client(ctx).Task.Create().SetRepo(t.Repo).SetIssueNumber(t.IssueNumber).SetState(t.State).
		SetNillableNextRunAt(t.NextRunAt).Exec(ctx))
}

// UpdateTask applies p to task id while it is still in state and at rev; "" and 0 skip those checks.
// It reports whether the task matched.
func (r *Repo) UpdateTask(ctx context.Context, id int, state string, rev int, p dto.TaskPatch) (bool, error) {
	u := r.client(ctx).Task.Update().Where(task.ID(id))
	if state != "" {
		u.Where(task.State(state))
	}
	if rev != 0 {
		u.Where(task.Rev(rev))
	}
	u.SetNillableState(p.State).SetNillableLastError(p.LastError).SetNillableResumeState(p.ResumeState).
		SetNillableWaitReason(p.WaitReason).SetNillableBranch(p.Branch).SetNillableWorktreePath(p.WorktreePath).
		SetNillableLastWriter(p.LastWriter).SetNillableHeadSha(p.HeadSha).SetNillableMergeSha(p.MergeSha).
		SetNillableApprovedReqVersion(p.ApprovedReqVersion).SetNillablePrNumber(p.PrNumber).
		SetNillableAttempts(p.Attempts).SetNillableVerifyRetries(p.VerifyRetries).
		SetNillableNextRunAt(p.NextRunAt).SetNillablePushedAt(p.PushedAt).SetNillableFinishedAt(p.FinishedAt).
		SetNillableWorkspaceCleanedAt(p.WorkspaceCleanedAt)
	if p.ClearNextRunAt && p.NextRunAt == nil {
		u.ClearNextRunAt()
	}
	if p.ClearWorkspaceCleanedAt && p.WorkspaceCleanedAt == nil {
		u.ClearWorkspaceCleanedAt()
	}
	if p.AddRev != 0 {
		u.AddRev(p.AddRev)
	}
	if p.AddAttempts != 0 {
		u.AddAttempts(p.AddAttempts)
	}
	if p.AddVerifyRetries != 0 {
		u.AddVerifyRetries(p.AddVerifyRetries)
	}
	if p.AddFixCount != 0 {
		u.AddFixCount(p.AddFixCount)
	}
	if p.AddReviewRounds != 0 {
		u.AddReviewRounds(p.AddReviewRounds)
	}
	n, err := u.Save(ctx)
	return n > 0, err
}
