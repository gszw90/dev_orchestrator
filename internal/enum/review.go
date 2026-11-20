package enum

// Verdict is the review agent's conclusion.
type Verdict string

const (
	VerdictPass      Verdict = "pass"
	VerdictFail      Verdict = "fail"
	VerdictUncertain Verdict = "uncertain"
)

// CIState aggregates the checks and statuses of a commit.
type CIState string

const (
	CISuccess CIState = "success"
	CIFailure CIState = "failure"
	CIPending CIState = "pending"
	CINone    CIState = "none"  // no checks reported yet
	CIAbsent  CIState = "no_ci" // still none after the grace period: the repository has no CI
)

// Severity is how serious a review finding is.
type Severity string

const (
	SeverityHigh   Severity = "high"
	SeverityMedium Severity = "medium"
	SeverityLow    Severity = "low"
)

// Severities lists every severity, most serious first.
var Severities = []Severity{SeverityHigh, SeverityMedium, SeverityLow}
