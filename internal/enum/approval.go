package enum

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
