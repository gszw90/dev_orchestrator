package dto

import (
	"time"

	"dev_orchestrator/internal/enum"
)

// Outbox is a pending external message; DedupeKey makes enqueueing idempotent.
type Outbox struct {
	ID            int
	Kind          enum.OutboxKind
	DedupeKey     string
	Payload       string
	Status        enum.OutboxStatus
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
	SentAt        *time.Time
}
