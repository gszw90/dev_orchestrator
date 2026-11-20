package dto

import (
	"errors"
	"fmt"
	"time"

	"dev_orchestrator/internal/enum"
)

// AgentRun is one codex/claude execution.
type AgentRun struct {
	ID         int
	TaskID     int
	Role       enum.AgentRole
	Agent      enum.AgentType
	Status     enum.RunStatus
	Result     string // AgentResult or ReviewResult JSON depending on Role; "" when there is none
	LogPath    string
	Error      string
	StartedAt  time.Time
	FinishedAt *time.Time
}

// AgentResult is the development / fix agent output (spec §6.2).
type AgentResult struct {
	Status        enum.ResultStatus `json:"status"`
	Summary       string            `json:"summary"`
	Changes       []FileChange      `json:"changes"`
	Tests         TestReport        `json:"tests"`
	BlockedReason string            `json:"blocked_reason"`
}

// FileChange describes one changed file.
type FileChange struct {
	Path        string `json:"path"`
	Description string `json:"description"`
}

// TestReport is what the agent says about the tests it ran.
type TestReport struct {
	Ran     bool   `json:"ran"`
	Command string `json:"command"`
	Passed  bool   `json:"passed"`
	Output  string `json:"output"`
}

// Validate checks the agent result rules.
func (r *AgentResult) Validate() error {
	switch r.Status {
	case enum.ResultDone:
		if r.Summary == "" {
			return errors.New("summary is required when done")
		}
	case enum.ResultBlocked:
		if r.BlockedReason == "" {
			return errors.New("blocked_reason is required when blocked")
		}
	default:
		return fmt.Errorf("invalid status %q", r.Status)
	}
	return nil
}
