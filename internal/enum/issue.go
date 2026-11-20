package enum

// IssueState is the GitHub state of an issue or pull request.
type IssueState string

const (
	IssueOpen   IssueState = "open"
	IssueClosed IssueState = "closed"
)

// Category is the issue type found by analysis.
type Category string

const (
	CategoryBug      Category = "bug"
	CategoryFeature  Category = "feature"
	CategoryDocs     Category = "docs"
	CategoryQuestion Category = "question"
	CategoryOther    Category = "other"
)

// Priority is the issue priority found by analysis.
type Priority string

const (
	PriorityP0 Priority = "p0"
	PriorityP1 Priority = "p1"
	PriorityP2 Priority = "p2"
	PriorityP3 Priority = "p3"
)

// Confidence is how sure analysis is that an issue is a duplicate.
type Confidence string

const (
	ConfidenceHigh   Confidence = "high"
	ConfidenceMedium Confidence = "medium"
	ConfidenceLow    Confidence = "low"
)

// DuplicatePolicy is what to do with an issue that has a high-confidence duplicate.
type DuplicatePolicy string

const (
	DuplicateHint DuplicatePolicy = "hint" // only mention it on the card
	DuplicateSkip DuplicatePolicy = "skip" // skip the task
)
