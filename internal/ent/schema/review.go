package schema

import (
	"dev_orchestrator/internal/enum"
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"dev_orchestrator/internal/dto"
)

// Review is one review round bound to a head SHA.
type Review struct{ ent.Schema }

func (Review) Mixin() []ent.Mixin { return []ent.Mixin{Base{}} }

func (Review) Fields() []ent.Field {
	return []ent.Field{
		field.Int("task_id"),
		field.Int("round"),
		field.String("head_sha"),
		field.Int("req_version"),
		field.String("ci_state").GoType(enum.CIState("")),
		field.String("verdict").GoType(enum.Verdict("")),
		field.Int("blocking_count"),
		field.JSON("result", dto.ReviewResult{}),
		field.Int("agent_run_id"),
	}
}

func (Review) Indexes() []ent.Index {
	return []ent.Index{index.Fields("task_id", "round").Unique()}
}
