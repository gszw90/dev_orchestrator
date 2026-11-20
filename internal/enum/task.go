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

// CleanPolicy is when a finished task's worktree is removed.
type CleanPolicy string

const (
	CleanNone      CleanPolicy = "none"      // never
	CleanImmediate CleanPolicy = "immediate" // right after the task finishes
	CleanRetain    CleanPolicy = "retain"    // after retain_days
)
