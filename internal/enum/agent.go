package enum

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

// AgentType is the coding agent CLI behind an agent provider.
type AgentType string

const (
	AgentCodex  AgentType = "codex"
	AgentClaude AgentType = "claude"
)

// ResultStatus is how a development / fix agent ended its work.
type ResultStatus string

const (
	ResultDone    ResultStatus = "done"
	ResultBlocked ResultStatus = "blocked"
)
