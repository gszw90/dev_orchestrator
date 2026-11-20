package dto

import (
	"regexp"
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
	ApprovedReqVersion int // 0 until a requirement is approved
	Branch             string
	WorktreePath       string
	LastWriter         enum.AgentRole
	PrNumber           int // 0 until the PR is opened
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

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// IsSHA reports whether s is a full lowercase git commit SHA.
func IsSHA(s string) bool { return shaPattern.MatchString(s) }
