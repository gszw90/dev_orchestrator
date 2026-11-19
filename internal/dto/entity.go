package dto

import (
	"time"

	"dev_orchestrator/internal/enum"
)

// Task is one automated attempt to resolve an issue.
type Task struct {
	ID                 int
	Repo               string
	IssueNumber        int
	State              enum.TaskState
	Rev                int // increments on every transition; cards carry it to detect staleness
	NextRunAt          *time.Time
	Attempts           int
	LastError          string
	ResumeState        enum.TaskState
	WaitReason         enum.WaitReason
	ApprovedReqVersion *int
	Branch             string
	WorktreePath       string
	LastWriter         enum.AgentRole
	PrNumber           *int
	HeadSha            string
	PushedAt           *time.Time
	VerifyRetries      int
	FixCount           int
	ReviewRounds       int
	MergeSha           string
	WorkspaceCleanedAt *time.Time
	FinishedAt         *time.Time
}

// TaskPatch lists the task fields to change: nil pointers and zero Add* leave a field as it is.
type TaskPatch struct {
	State, ResumeState                      *enum.TaskState
	WaitReason                              *enum.WaitReason
	LastWriter                              *enum.AgentRole
	LastError, Branch, WorktreePath         *string
	HeadSha, MergeSha                       *string
	ApprovedReqVersion, PrNumber            *int
	Attempts, VerifyRetries                 *int
	NextRunAt, PushedAt, FinishedAt         *time.Time
	WorkspaceCleanedAt                      *time.Time
	ClearNextRunAt, ClearWorkspaceCleanedAt bool
	AddRev, AddAttempts, AddVerifyRetries   int
	AddFixCount, AddReviewRounds            int
}

// Issue is the local copy of a GitHub issue.
type Issue struct {
	Repo        string
	Number      int
	Title       string
	Body        string
	Author      string
	State       string
	Labels      []string
	Comments    []Comment
	HTMLURL     string
	GhUpdatedAt time.Time
	SyncedAt    time.Time
}

// Requirement is one analyzed version of an issue's requirement.
type Requirement struct {
	TaskID   int
	Version  int
	Analysis IssueAnalysis
	Feedback string
}

// Approval records one accepted card action.
type Approval struct {
	TaskID         int
	Action         enum.Action
	OperatorOpenID string
	TaskRev        int
	ReqVersion     *int
	HeadSha        string
	Input          string
}

// AgentRun is one codex/claude execution.
type AgentRun struct {
	ID         int
	TaskID     int
	Role       enum.AgentRole
	Agent      string
	Status     enum.RunStatus
	Result     *string // AgentResult or ReviewResult JSON depending on Role
	LogPath    string
	Error      string
	StartedAt  time.Time
	FinishedAt *time.Time
}

// Review is the verdict of one review round.
type Review struct {
	TaskID        int
	Round         int
	HeadSha       string
	ReqVersion    int
	CiState       enum.CIState
	Verdict       enum.Verdict
	BlockingCount int
	Result        ReviewResult
	AgentRunID    int
}

// LLMRequest records one LLM call.
type LLMRequest struct {
	TaskID       int
	Purpose      string
	Provider     string
	Model        string
	InputTokens  *int
	OutputTokens *int
	LatencyMs    int64
	Status       enum.LLMStatus
	Error        string
}

// Event is an audit record; TaskID 0 and SourceID "" mean none.
type Event struct {
	TaskID    int
	Kind      enum.EventKind
	SourceID  string // external event id, unique when set
	FromState enum.TaskState
	ToState   enum.TaskState
	Detail    map[string]any
}

// Outbox is a pending external message; DedupeKey makes enqueueing idempotent.
type Outbox struct {
	ID            int
	Kind          enum.OutboxKind
	DedupeKey     string
	Payload       string
	Status        enum.OutboxStatus
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
	SentAt        *time.Time
}
