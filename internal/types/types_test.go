package types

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

func TestAgentResultValidate(t *testing.T) {
	for _, c := range []struct {
		r  AgentResult
		ok bool
	}{
		{AgentResult{Status: "done", Summary: "s"}, true},
		{AgentResult{Status: "done"}, false},
		{AgentResult{Status: "blocked", BlockedReason: "why"}, true},
		{AgentResult{Status: "blocked"}, false},
		{AgentResult{Status: "maybe", Summary: "s"}, false},
	} {
		if err := c.r.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: err = %v", c.r, err)
		}
	}
}

func TestReviewResultValidate(t *testing.T) {
	r := ReviewResult{Verdict: "fail", Coverage: []CriterionNote{{}},
		Findings: []Finding{{Severity: "high", Blocking: true}, {Severity: "low"}}}
	if err := r.Validate(1); err != nil || r.BlockingCount() != 1 {
		t.Fatalf("err=%v blocking=%d", err, r.BlockingCount())
	}
	if r.Validate(2) == nil {
		t.Error("coverage count mismatch must fail")
	}
	r.Findings[1].Severity = "minor"
	if r.Validate(1) == nil {
		t.Error("bad severity must fail")
	}
	if (&ReviewResult{Verdict: "ok"}).Validate(0) == nil {
		t.Error("bad verdict must fail")
	}
}

func TestIsSHA(t *testing.T) {
	if !IsSHA("0123456789abcdef0123456789abcdef01234567") || IsSHA("abc") || IsSHA("0123456789ABCDEF0123456789abcdef01234567") {
		t.Fatal("IsSHA wrong")
	}
}
