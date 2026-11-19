package schema

import (
	"dev_orchestrator/internal/enum"
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// LLMRequest records one internal LLM call.
type LLMRequest struct{ ent.Schema }

func (LLMRequest) Mixin() []ent.Mixin { return []ent.Mixin{Base{}} }

func (LLMRequest) Fields() []ent.Field {
	return []ent.Field{
		field.Int("task_id").Optional().Nillable(),
		field.String("purpose"),
		field.String("provider"),
		field.String("model"),
		field.Int("input_tokens").Optional().Nillable(),
		field.Int("output_tokens").Optional().Nillable(),
		field.Int64("latency_ms"),
		field.String("status").GoType(enum.LLMStatus("")),
		field.Text("error").Default(""),
	}
}

func (LLMRequest) Indexes() []ent.Index {
	return []ent.Index{index.Fields("task_id")}
}
