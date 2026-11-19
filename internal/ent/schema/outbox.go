package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Outbox holds messages written with state changes and delivered asynchronously.
type Outbox struct{ ent.Schema }

func (Outbox) Mixin() []ent.Mixin { return []ent.Mixin{Base{}} }

func (Outbox) Fields() []ent.Field {
	return []ent.Field{
		field.String("kind"),
		field.String("dedupe_key").Unique(),
		field.Text("payload"),
		field.String("status").Default("pending"),
		field.Int("attempts").Default(0),
		field.Time("next_attempt_at"),
		field.Text("last_error").Default(""),
		field.Time("sent_at").Optional().Nillable(),
	}
}

func (Outbox) Indexes() []ent.Index {
	return []ent.Index{index.Fields("status", "next_attempt_at")}
}
