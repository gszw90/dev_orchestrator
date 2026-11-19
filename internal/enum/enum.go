// Package enum holds the string enums stored by ent and used by dto and biz.
package enum

// TaskState is a task's position in the workflow (spec §4.1).
type TaskState string

const (
	TaskAnalyzing           TaskState = "analyzing"
	TaskAwaitingRequirement TaskState = "awaiting_requirement"
	TaskPaused              TaskState = "paused"
	TaskDeveloping          TaskState = "developing"
	TaskVerifying           TaskState = "verifying"
	TaskPublishing          TaskState = "publishing"
	TaskCIPending           TaskState = "ci_pending"
	TaskReviewing           TaskState = "reviewing"
	TaskFixing              TaskState = "fixing"
	TaskAwaitingDecision    TaskState = "awaiting_decision"
	TaskBlocked             TaskState = "blocked"
	TaskAwaitingMerge       TaskState = "awaiting_merge"
	TaskMerging             TaskState = "merging"
	TaskClosing             TaskState = "closing"
	TaskManual              TaskState = "manual"
	TaskQuotaPaused         TaskState = "quota_paused"
	TaskFailed              TaskState = "failed"
	TaskCompleted           TaskState = "completed"
	TaskRejected            TaskState = "rejected"
	TaskSkipped             TaskState = "skipped"
	TaskCancelled           TaskState = "cancelled"
)

// WaitReason says why a task waits in awaiting_decision.
type WaitReason string

const (
	WaitAgentBlocked WaitReason = "agent_blocked"
	WaitVerifyFailed WaitReason = "verify_failed"
	WaitCIFailed     WaitReason = "ci_failed"
	WaitReviewFailed WaitReason = "review_failed"
	WaitBranchMoved  WaitReason = "branch_moved"
	WaitMergeBlocked WaitReason = "merge_blocked"
	WaitSecretLeak   WaitReason = "secret_leak"
)

// Action is a card button the owner can click.
type Action string

const (
	ActApproveRequirement Action = "approve_requirement"
	ActReviseRequirement  Action = "revise_requirement"
	ActPause              Action = "pause"
	ActResume             Action = "resume"
	ActReject             Action = "reject"
	ActReopen             Action = "reopen"
	ActAutoFix            Action = "auto_fix"
	ActReReview           Action = "re_review"
	ActTakeover           Action = "takeover"
	ActApproveMerge       Action = "approve_merge"
	ActRetry              Action = "retry"
	ActContinue           Action = "continue"
)

// AgentRole is what an agent run is asked to do.
type AgentRole string

const (
	RoleDevelopment AgentRole = "development"
	RoleReview      AgentRole = "review"
	RoleFix         AgentRole = "fix"
)

// RunStatus is the outcome of an agent run.
type RunStatus string

const (
	RunRunning     RunStatus = "running"
	RunSucceeded   RunStatus = "succeeded"
	RunFailed      RunStatus = "failed"
	RunQuota       RunStatus = "quota"
	RunInterrupted RunStatus = "interrupted"
)

// Verdict is the review agent's conclusion.
type Verdict string

const (
	VerdictPass      Verdict = "pass"
	VerdictFail      Verdict = "fail"
	VerdictUncertain Verdict = "uncertain"
)

// CIState aggregates the checks and statuses of a commit.
type CIState string

const (
	CISuccess CIState = "success"
	CIFailure CIState = "failure"
	CIPending CIState = "pending"
	CINone    CIState = "none"  // no checks reported yet
	CIAbsent  CIState = "no_ci" // still none after the grace period: the repository has no CI
)

// LLMStatus is the outcome of an LLM call.
type LLMStatus string

const (
	LLMOK            LLMStatus = "ok"
	LLMError         LLMStatus = "error"
	LLMInvalidOutput LLMStatus = "invalid_output"
)

// EventKind classifies audit events.
type EventKind string

const (
	EventTransition EventKind = "transition"
	EventCardAction EventKind = "card_action"
)

// OutboxKind is the channel of an outbox message.
type OutboxKind string

const (
	OutboxCard    OutboxKind = "feishu_card"
	OutboxText    OutboxKind = "feishu_text"
	OutboxComment OutboxKind = "github_comment"
)

// OutboxStatus is the delivery state of an outbox message.
type OutboxStatus string

const (
	OutboxPending OutboxStatus = "pending"
	OutboxSent    OutboxStatus = "sent"
	OutboxDead    OutboxStatus = "dead"
)
