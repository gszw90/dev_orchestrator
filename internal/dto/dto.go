// Package dto holds structured AI outputs shared by the store, workflow and agent layers.
package dto

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"dev_orchestrator/internal/enum"
)

// Comment is one GitHub issue comment kept in the local issue copy.
type Comment struct {
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// IssueAnalysis is the internal LLM output for one issue (spec §6.3).
type IssueAnalysis struct {
	Category           string      `json:"category"`
	Priority           string      `json:"priority"`
	Summary            string      `json:"summary"`
	Requirement        string      `json:"requirement"`
	AcceptanceCriteria []string    `json:"acceptance_criteria"`
	UnclearPoints      []string    `json:"unclear_points"`
	Risks              []string    `json:"risks"`
	Duplicates         []Duplicate `json:"duplicates"`
}

// Duplicate is one suspected duplicate issue.
type Duplicate struct {
	Number     int    `json:"number"`
	Reason     string `json:"reason"`
	Confidence string `json:"confidence"`
}

// Validate checks enums and required fields; candidates are the issue numbers shown to the model.
func (a *IssueAnalysis) Validate(self int, candidates []int) error {
	if !slices.Contains([]string{"bug", "feature", "docs", "question", "other"}, a.Category) {
		return fmt.Errorf("invalid category %q", a.Category)
	}
	if !slices.Contains([]string{"p0", "p1", "p2", "p3"}, a.Priority) {
		return fmt.Errorf("invalid priority %q", a.Priority)
	}
	if a.Summary == "" || a.Requirement == "" {
		return errors.New("summary and requirement are required")
	}
	if len(a.AcceptanceCriteria) == 0 {
		return errors.New("acceptance_criteria is empty")
	}
	for _, d := range a.Duplicates {
		if d.Number == self || !slices.Contains(candidates, d.Number) {
			return fmt.Errorf("duplicate #%d is not a candidate", d.Number)
		}
		if !slices.Contains([]string{"high", "medium", "low"}, d.Confidence) {
			return fmt.Errorf("invalid confidence %q", d.Confidence)
		}
	}
	return nil
}

// HasHighDuplicate reports whether the analysis found a high-confidence duplicate.
func (a *IssueAnalysis) HasHighDuplicate() bool {
	return slices.ContainsFunc(a.Duplicates, func(d Duplicate) bool { return d.Confidence == "high" })
}

// AgentResult is the development / fix agent output (spec §6.2).
type AgentResult struct {
	Status        string       `json:"status"`
	Summary       string       `json:"summary"`
	Changes       []FileChange `json:"changes"`
	Tests         TestReport   `json:"tests"`
	BlockedReason string       `json:"blocked_reason"`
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
	case "done":
		if r.Summary == "" {
			return errors.New("summary is required when done")
		}
	case "blocked":
		if r.BlockedReason == "" {
			return errors.New("blocked_reason is required when blocked")
		}
	default:
		return fmt.Errorf("invalid status %q", r.Status)
	}
	return nil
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
	Severity   string `json:"severity"`
	Blocking   bool   `json:"blocking"`
	Title      string `json:"title"`
	Detail     string `json:"detail"`
	File       string `json:"file"`
	Line       int    `json:"line"`
	Suggestion string `json:"suggestion"`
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
		if !slices.Contains([]string{"high", "medium", "low"}, f.Severity) {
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

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// IsSHA reports whether s is a full lowercase git commit SHA.
func IsSHA(s string) bool { return shaPattern.MatchString(s) }
