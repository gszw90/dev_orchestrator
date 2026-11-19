package schema

import (
	"dev_orchestrator/internal/enum"
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Event is the audit trail; source_id dedupes redelivered Feishu callbacks.
type Event struct{ ent.Schema }

func (Event) Mixin() []ent.Mixin { return []ent.Mixin{Base{}} }

func (Event) Fields() []ent.Field {
	return []ent.Field{
		field.Int("task_id").Optional().Nillable(),
		field.String("kind").GoType(enum.EventKind("")),
		field.String("source_id").Optional().Nillable().Unique(),
		field.String("from_state").GoType(enum.TaskState("")).Default(""),
		field.String("to_state").GoType(enum.TaskState("")).Default(""),
		field.JSON("detail", map[string]any{}).Default(map[string]any{}),
	}
}

func (Event) Indexes() []ent.Index {
	return []ent.Index{index.Fields("task_id")}
}
