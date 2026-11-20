package schema

import (
	"dev_orchestrator/internal/enum"
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// AgentRun is one coding agent process execution.
type AgentRun struct{ ent.Schema }

func (AgentRun) Mixin() []ent.Mixin { return []ent.Mixin{Base{}} }

func (AgentRun) Fields() []ent.Field {
	return []ent.Field{
		field.Int("task_id"),
		field.String("role").GoType(enum.AgentRole("")),
		field.String("agent").GoType(enum.AgentType("")),
		field.String("status").GoType(enum.RunStatus("")),
		field.Int("exit_code").Optional().Nillable(),
		// result is AgentResult or ReviewResult JSON depending on role.
		field.Text("result").Optional().Nillable(),
		field.String("log_path"),
		field.Text("error").Default(""),
		field.Time("started_at"),
		field.Time("finished_at").Optional().Nillable(),
	}
}

func (AgentRun) Indexes() []ent.Index {
	return []ent.Index{index.Fields("task_id")}
}
