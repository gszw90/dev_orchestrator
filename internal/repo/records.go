package repo

import (
	"context"
	"time"

	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/agentrun"
	"dev_orchestrator/internal/ent/approval"
	"dev_orchestrator/internal/ent/issue"
	"dev_orchestrator/internal/ent/outbox"
	"dev_orchestrator/internal/ent/requirement"
	"dev_orchestrator/internal/ent/review"
	"dev_orchestrator/internal/ent/synccursor"
)

// nilIfZero maps the dto "none" value onto NULL.
func nilIfZero[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

func toIssue(is *ent.Issue) *dto.Issue {
	return &dto.Issue{
		Repo: is.Repo, Number: is.Number, Title: is.Title, Body: is.Body, Author: is.Author, State: is.State,
		Labels: is.Labels, Comments: is.Comments, HTMLURL: is.HTMLURL, GhUpdatedAt: is.GhUpdatedAt, SyncedAt: is.SyncedAt,
	}
}

// Issue loads the local copy of an issue.
func (r *Repo) Issue(ctx context.Context, repo string, number int) (*dto.Issue, error) {
	is, err := r.client(ctx).Issue.Query().Where(issue.Repo(repo), issue.Number(number)).Only(ctx)
	if err != nil {
		return nil, wrap(err)
	}
	return toIssue(is), nil
}

// OtherIssues lists up to limit issues of repo except number, newest first.
func (r *Repo) OtherIssues(ctx context.Context, repo string, number, limit int) ([]*dto.Issue, error) {
	list, err := r.client(ctx).Issue.Query().Where(issue.Repo(repo), issue.NumberNEQ(number)).
		Order(ent.Desc(issue.FieldNumber)).Limit(limit).All(ctx)
	out := make([]*dto.Issue, len(list))
	for i, is := range list {
		out[i] = toIssue(is)
	}
	return out, err
}

// SaveIssue inserts or refreshes the local copy of an issue.
func (r *Repo) SaveIssue(ctx context.Context, is dto.Issue) error {
	return r.client(ctx).Issue.Create().SetRepo(is.Repo).SetNumber(is.Number).SetTitle(is.Title).
		SetBody(is.Body).SetAuthor(is.Author).SetState(is.State).SetLabels(is.Labels).SetComments(is.Comments).
		SetHTMLURL(is.HTMLURL).SetGhUpdatedAt(is.GhUpdatedAt).SetSyncedAt(is.SyncedAt).
		OnConflictColumns(issue.FieldRepo, issue.FieldNumber).UpdateNewValues().Exec(ctx)
}

// IssuesSince returns the sync cursor of repo, or nil before the first sync.
func (r *Repo) IssuesSince(ctx context.Context, repo string) (*time.Time, error) {
	c, err := r.client(ctx).SyncCursor.Query().Where(synccursor.Repo(repo)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c.IssuesSince, nil
}

// SetIssuesSince moves the sync cursor of repo.
func (r *Repo) SetIssuesSince(ctx context.Context, repo string, since time.Time) error {
	return r.client(ctx).SyncCursor.Create().SetRepo(repo).SetIssuesSince(since).
		OnConflictColumns(synccursor.FieldRepo).UpdateIssuesSince().Exec(ctx)
}

func toRequirement(q *ent.Requirement) *dto.Requirement {
	return &dto.Requirement{TaskID: q.TaskID, Version: q.Version, Analysis: q.Analysis, Feedback: q.Feedback}
}

// LatestRequirement loads the newest requirement version of a task.
func (r *Repo) LatestRequirement(ctx context.Context, taskID int) (*dto.Requirement, error) {
	q, err := r.client(ctx).Requirement.Query().Where(requirement.TaskID(taskID)).
		Order(ent.Desc(requirement.FieldVersion)).First(ctx)
	if err != nil {
		return nil, wrap(err)
	}
	return toRequirement(q), nil
}

// Requirement loads one requirement version of a task.
func (r *Repo) Requirement(ctx context.Context, taskID, version int) (*dto.Requirement, error) {
	q, err := r.client(ctx).Requirement.Query().
		Where(requirement.TaskID(taskID), requirement.Version(version)).Only(ctx)
	if err != nil {
		return nil, wrap(err)
	}
	return toRequirement(q), nil
}

// CreateRequirement stores a new requirement version.
func (r *Repo) CreateRequirement(ctx context.Context, q dto.Requirement) error {
	return wrap(r.client(ctx).Requirement.Create().SetTaskID(q.TaskID).SetVersion(q.Version).
		SetAnalysis(q.Analysis).SetFeedback(q.Feedback).Exec(ctx))
}

// LatestApproval loads the newest approval of action on a task.
func (r *Repo) LatestApproval(ctx context.Context, taskID int, action string) (*dto.Approval, error) {
	a, err := r.client(ctx).Approval.Query().Where(approval.TaskID(taskID), approval.Action(action)).
		Order(ent.Desc(approval.FieldID)).First(ctx)
	if err != nil {
		return nil, wrap(err)
	}
	return &dto.Approval{TaskID: a.TaskID, Action: a.Action, OperatorOpenID: a.OperatorOpenID, TaskRev: a.TaskRev,
		ReqVersion: a.ReqVersion, HeadSha: a.HeadSha, Input: a.Input}, nil
}

// CreateApproval records an accepted card action.
func (r *Repo) CreateApproval(ctx context.Context, a dto.Approval) error {
	return r.client(ctx).Approval.Create().SetTaskID(a.TaskID).SetAction(a.Action).
		SetOperatorOpenID(a.OperatorOpenID).SetTaskRev(a.TaskRev).SetNillableReqVersion(a.ReqVersion).
		SetHeadSha(a.HeadSha).SetInput(a.Input).Exec(ctx)
}

// LatestReview loads the newest review round of a task, on headSHA when it is not "".
func (r *Repo) LatestReview(ctx context.Context, taskID int, headSHA string) (*dto.Review, error) {
	q := r.client(ctx).Review.Query().Where(review.TaskID(taskID))
	if headSHA != "" {
		q.Where(review.HeadSha(headSHA))
	}
	rv, err := q.Order(ent.Desc(review.FieldRound)).First(ctx)
	if err != nil {
		return nil, wrap(err)
	}
	return &dto.Review{TaskID: rv.TaskID, Round: rv.Round, HeadSha: rv.HeadSha, ReqVersion: rv.ReqVersion,
		CiState: rv.CiState, Verdict: rv.Verdict, BlockingCount: rv.BlockingCount, Result: rv.Result,
		AgentRunID: rv.AgentRunID}, nil
}

// CreateReview stores one review round.
func (r *Repo) CreateReview(ctx context.Context, rv dto.Review) error {
	return wrap(r.client(ctx).Review.Create().SetTaskID(rv.TaskID).SetRound(rv.Round).SetHeadSha(rv.HeadSha).
		SetReqVersion(rv.ReqVersion).SetCiState(rv.CiState).SetVerdict(rv.Verdict).
		SetBlockingCount(rv.BlockingCount).SetResult(rv.Result).SetAgentRunID(rv.AgentRunID).Exec(ctx))
}

// CreateAgentRun records a started agent run and returns its id.
func (r *Repo) CreateAgentRun(ctx context.Context, a dto.AgentRun) (int, error) {
	run, err := r.client(ctx).AgentRun.Create().SetTaskID(a.TaskID).SetRole(a.Role).SetAgent(a.Agent).
		SetStatus(a.Status).SetLogPath(a.LogPath).SetStartedAt(a.StartedAt).Save(ctx)
	if err != nil {
		return 0, err
	}
	return run.ID, nil
}

// FinishAgentRun stores the outcome of agent run a.ID.
func (r *Repo) FinishAgentRun(ctx context.Context, a dto.AgentRun) error {
	return r.client(ctx).AgentRun.UpdateOneID(a.ID).SetStatus(a.Status).SetError(a.Error).
		SetNillableResult(a.Result).SetLogPath(a.LogPath).SetNillableFinishedAt(a.FinishedAt).Exec(ctx)
}

// LatestAgentRun loads the newest run of a task in roles, with status when it is not "".
func (r *Repo) LatestAgentRun(ctx context.Context, taskID int, status string, roles ...string) (*dto.AgentRun, error) {
	q := r.client(ctx).AgentRun.Query().Where(agentrun.TaskID(taskID), agentrun.RoleIn(roles...))
	if status != "" {
		q.Where(agentrun.Status(status))
	}
	a, err := q.Order(ent.Desc(agentrun.FieldID)).First(ctx)
	if err != nil {
		return nil, wrap(err)
	}
	return &dto.AgentRun{ID: a.ID, TaskID: a.TaskID, Role: a.Role, Agent: a.Agent, Status: a.Status, Result: a.Result,
		LogPath: a.LogPath, Error: a.Error, StartedAt: a.StartedAt, FinishedAt: a.FinishedAt}, nil
}

// CreateLLMRequest records one LLM call.
func (r *Repo) CreateLLMRequest(ctx context.Context, q dto.LLMRequest) error {
	return r.client(ctx).LLMRequest.Create().SetNillableTaskID(nilIfZero(q.TaskID)).SetPurpose(q.Purpose).
		SetProvider(q.Provider).SetModel(q.Model).SetNillableInputTokens(q.InputTokens).
		SetNillableOutputTokens(q.OutputTokens).SetLatencyMs(q.LatencyMs).SetStatus(q.Status).SetError(q.Error).Exec(ctx)
}

// CreateEvent records an audit event; ErrDuplicate means its SourceID was already recorded.
func (r *Repo) CreateEvent(ctx context.Context, ev dto.Event) error {
	c := r.client(ctx).Event.Create().SetNillableTaskID(nilIfZero(ev.TaskID)).SetKind(ev.Kind).
		SetNillableSourceID(nilIfZero(ev.SourceID)).SetFromState(ev.FromState).SetToState(ev.ToState)
	if ev.Detail != nil {
		c.SetDetail(ev.Detail)
	}
	return wrap(c.Exec(ctx))
}

// EnqueueOutbox stores a pending message; ErrDuplicate means its DedupeKey is already queued.
func (r *Repo) EnqueueOutbox(ctx context.Context, m dto.Outbox) error {
	return wrap(r.client(ctx).Outbox.Create().SetKind(m.Kind).SetDedupeKey(m.DedupeKey).SetPayload(m.Payload).
		SetNextAttemptAt(m.NextAttemptAt).Exec(ctx))
}

// DueOutbox lists pending messages due by now, oldest first.
func (r *Repo) DueOutbox(ctx context.Context, now time.Time, limit int) ([]*dto.Outbox, error) {
	list, err := r.client(ctx).Outbox.Query().Where(outbox.Status("pending"), outbox.NextAttemptAtLTE(now)).
		Order(ent.Asc(outbox.FieldID)).Limit(limit).All(ctx)
	out := make([]*dto.Outbox, len(list))
	for i, m := range list {
		out[i] = &dto.Outbox{ID: m.ID, Kind: m.Kind, DedupeKey: m.DedupeKey, Payload: m.Payload, Status: m.Status,
			Attempts: m.Attempts, NextAttemptAt: m.NextAttemptAt, LastError: m.LastError, SentAt: m.SentAt}
	}
	return out, err
}

// UpdateOutbox stores the delivery state of message m.ID.
func (r *Repo) UpdateOutbox(ctx context.Context, m dto.Outbox) error {
	return r.client(ctx).Outbox.UpdateOneID(m.ID).SetStatus(m.Status).SetAttempts(m.Attempts).
		SetLastError(m.LastError).SetNextAttemptAt(m.NextAttemptAt).SetNillableSentAt(m.SentAt).Exec(ctx)
}
