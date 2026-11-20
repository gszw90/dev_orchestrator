package enum

// OutboxKind is the channel of an outbox message.
type OutboxKind string

const (
	OutboxCard    OutboxKind = "feishu_card"
	OutboxText    OutboxKind = "feishu_text"
	OutboxComment OutboxKind = "github_comment"
)

// OutboxStatus is the delivery state of an outbox message.
type OutboxStatus string

const (
	OutboxPending OutboxStatus = "pending"
	OutboxSent    OutboxStatus = "sent"
	OutboxDead    OutboxStatus = "dead"
)
