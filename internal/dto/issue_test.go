package dto

import "testing"

func validAnalysis() IssueAnalysis {
	return IssueAnalysis{Category: "bug", Priority: "p1", Summary: "s", Requirement: "r",
		AcceptanceCriteria: []string{"a"}, Duplicates: []Duplicate{{Number: 2, Confidence: "high"}}}
}

func TestIssueAnalysisValidate(t *testing.T) {
	a := validAnalysis()
	if err := a.Validate(1, []int{2, 3}); err != nil || !a.HasHighDuplicate() {
		t.Fatalf("valid analysis rejected: %v", err)
	}
	bad := map[string]func(*IssueAnalysis){
		"category":       func(a *IssueAnalysis) { a.Category = "chore" },
		"priority":       func(a *IssueAnalysis) { a.Priority = "high" },
		"summary":        func(a *IssueAnalysis) { a.Summary = "" },
		"criteria":       func(a *IssueAnalysis) { a.AcceptanceCriteria = nil },
		"self duplicate": func(a *IssueAnalysis) { a.Duplicates[0].Number = 1 },
		"unknown dup":    func(a *IssueAnalysis) { a.Duplicates[0].Number = 9 },
		"bad confidence": func(a *IssueAnalysis) { a.Duplicates[0].Confidence = "sure" },
	}
	for name, mutate := range bad {
		a := validAnalysis()
		mutate(&a)
		if a.Validate(1, []int{2, 3}) == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
