package dto

import "testing"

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
