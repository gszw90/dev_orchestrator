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
