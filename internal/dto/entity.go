package dto

import "time"

// Task is one automated attempt to resolve an issue.
type Task struct {
	ID                 int
	Repo               string
	IssueNumber        int
	State              string
	Rev                int // increments on every transition; cards carry it to detect staleness
	NextRunAt          *time.Time
	Attempts           int
	LastError          string
	ResumeState        string
	WaitReason         string
	ApprovedReqVersion *int
	Branch             string
	WorktreePath       string
	LastWriter         string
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
	State, LastError, ResumeState, WaitReason *string
	Branch, WorktreePath, LastWriter          *string
	HeadSha, MergeSha                         *string
	ApprovedReqVersion, PrNumber              *int
	Attempts, VerifyRetries                   *int
	NextRunAt, PushedAt, FinishedAt           *time.Time
	WorkspaceCleanedAt                        *time.Time
	ClearNextRunAt, ClearWorkspaceCleanedAt   bool
	AddRev, AddAttempts, AddVerifyRetries     int
	AddFixCount, AddReviewRounds              int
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
	Action         string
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
	Role       string
	Agent      string
	Status     string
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
	CiState       string
	Verdict       string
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
	Status       string
	Error        string
}

// Event is an audit record; TaskID 0 and SourceID "" mean none.
type Event struct {
	TaskID    int
	Kind      string
	SourceID  string // external event id, unique when set
	FromState string
	ToState   string
	Detail    map[string]any
}

// Outbox is a pending external message; DedupeKey makes enqueueing idempotent.
type Outbox struct {
	ID            int
	Kind          string
	DedupeKey     string
	Payload       string
	Status        string
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
	SentAt        *time.Time
}
