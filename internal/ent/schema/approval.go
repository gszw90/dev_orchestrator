package schema

import (
	"dev_orchestrator/internal/enum"
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Approval is one owner card decision.
type Approval struct{ ent.Schema }

func (Approval) Mixin() []ent.Mixin { return []ent.Mixin{Base{}} }

func (Approval) Fields() []ent.Field {
	return []ent.Field{
		field.Int("task_id"),
		field.String("action").GoType(enum.Action("")),
		field.String("operator_open_id"),
		field.Int("task_rev"),
		field.Int("req_version").Optional().Nillable(),
		field.String("head_sha").Default(""),
		field.Text("input").Default(""),
	}
}

func (Approval) Indexes() []ent.Index {
	return []ent.Index{index.Fields("task_id", "action")}
}
