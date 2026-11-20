package dto

import "dev_orchestrator/internal/enum"

// Event is an audit record; TaskID 0 and SourceID "" mean none.
type Event struct {
	TaskID    int
	Kind      enum.EventKind
	SourceID  string // external event id, unique when set
	FromState enum.TaskState
	ToState   enum.TaskState
	Detail    map[string]any
}
