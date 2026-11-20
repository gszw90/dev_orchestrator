package dto

import (
	"fmt"
	"slices"

	"dev_orchestrator/internal/enum"
)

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

// ReviewResult is the review agent output (spec §6.4).
type ReviewResult struct {
	Verdict  enum.Verdict    `json:"verdict"`
	Summary  string          `json:"summary"`
	Coverage []CriterionNote `json:"coverage"`
	Findings []Finding       `json:"findings"`
}

// CriterionNote tells whether one acceptance criterion is met.
type CriterionNote struct {
	Criterion string `json:"criterion"`
	Met       bool   `json:"met"`
	Note      string `json:"note"`
}

// Finding is one review issue.
type Finding struct {
	Severity   enum.Severity `json:"severity"`
	Blocking   bool          `json:"blocking"`
	Title      string        `json:"title"`
	Detail     string        `json:"detail"`
	File       string        `json:"file"`
	Line       int           `json:"line"`
	Suggestion string        `json:"suggestion"`
}

// Validate checks enums and that every acceptance criterion is covered.
func (r *ReviewResult) Validate(criteria int) error {
	if !slices.Contains([]enum.Verdict{enum.VerdictPass, enum.VerdictFail, enum.VerdictUncertain}, r.Verdict) {
		return fmt.Errorf("invalid verdict %q", r.Verdict)
	}
	if len(r.Coverage) != criteria {
		return fmt.Errorf("coverage has %d items, want %d", len(r.Coverage), criteria)
	}
	for _, f := range r.Findings {
		if !slices.Contains(enum.Severities, f.Severity) {
			return fmt.Errorf("invalid severity %q", f.Severity)
		}
	}
	return nil
}

// BlockingCount counts blocking findings.
func (r *ReviewResult) BlockingCount() int {
	n := 0
	for _, f := range r.Findings {
		if f.Blocking {
			n++
		}
	}
	return n
}
