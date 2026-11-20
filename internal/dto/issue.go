package dto

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"dev_orchestrator/internal/enum"
)

// Issue is the local copy of a GitHub issue.
type Issue struct {
	Repo        string
	Number      int
	Title       string
	Body        string
	Author      string
	State       enum.IssueState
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
	Category           enum.Category `json:"category"`
	Priority           enum.Priority `json:"priority"`
	Summary            string        `json:"summary"`
	Requirement        string        `json:"requirement"`
	AcceptanceCriteria []string      `json:"acceptance_criteria"`
	UnclearPoints      []string      `json:"unclear_points"`
	Risks              []string      `json:"risks"`
	Duplicates         []Duplicate   `json:"duplicates"`
}

// Duplicate is one suspected duplicate issue.
type Duplicate struct {
	Number     int             `json:"number"`
	Reason     string          `json:"reason"`
	Confidence enum.Confidence `json:"confidence"`
}

// Validate checks enums and required fields; candidates are the issue numbers shown to the model.
func (a *IssueAnalysis) Validate(self int, candidates []int) error {
	if !slices.Contains([]enum.Category{enum.CategoryBug, enum.CategoryFeature, enum.CategoryDocs, enum.CategoryQuestion, enum.CategoryOther}, a.Category) {
		return fmt.Errorf("invalid category %q", a.Category)
	}
	if !slices.Contains([]enum.Priority{enum.PriorityP0, enum.PriorityP1, enum.PriorityP2, enum.PriorityP3}, a.Priority) {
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
		if !slices.Contains([]enum.Confidence{enum.ConfidenceHigh, enum.ConfidenceMedium, enum.ConfidenceLow}, d.Confidence) {
			return fmt.Errorf("invalid confidence %q", d.Confidence)
		}
	}
	return nil
}

// HasHighDuplicate reports whether the analysis found a high-confidence duplicate.
func (a *IssueAnalysis) HasHighDuplicate() bool {
	return slices.ContainsFunc(a.Duplicates, func(d Duplicate) bool { return d.Confidence == enum.ConfidenceHigh })
}
