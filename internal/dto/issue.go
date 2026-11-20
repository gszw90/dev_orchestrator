package dto

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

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
