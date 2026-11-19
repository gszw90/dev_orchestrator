package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"dev_orchestrator/internal/types"
)

// Requirement is one AI-generated requirement version of a task.
type Requirement struct{ ent.Schema }

func (Requirement) Mixin() []ent.Mixin { return []ent.Mixin{Base{}} }

func (Requirement) Fields() []ent.Field {
	return []ent.Field{
		field.Int("task_id"),
		field.Int("version"),
		field.JSON("analysis", types.IssueAnalysis{}),
		field.Text("feedback").Default(""),
	}
}

func (Requirement) Indexes() []ent.Index {
	return []ent.Index{index.Fields("task_id", "version").Unique()}
}
