package enum

// EventKind classifies audit events.
type EventKind string

const (
	EventTransition EventKind = "transition"
	EventCardAction EventKind = "card_action"
)
