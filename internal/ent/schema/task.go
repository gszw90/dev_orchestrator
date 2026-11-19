package schema

import (
	"dev_orchestrator/internal/enum"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Task is the lifecycle of one issue; its state doubles as the work queue.
type Task struct{ ent.Schema }

func (Task) Mixin() []ent.Mixin { return []ent.Mixin{Base{}} }

func (Task) Fields() []ent.Field {
	return []ent.Field{
		field.String("repo"),
		field.Int("issue_number"),
		field.String("state").GoType(enum.TaskState("")),
		// rev increments on every transition; cards carry it to detect staleness.
		field.Int("rev").Default(1),
		field.Time("next_run_at").Optional().Nillable(),
		field.Int("attempts").Default(0),
		field.Text("last_error").Default(""),
		field.String("resume_state").GoType(enum.TaskState("")).Default(""),
		field.String("wait_reason").GoType(enum.WaitReason("")).Default(""),
		field.Int("approved_req_version").Optional().Nillable(),
		field.String("branch").Default(""),
		field.String("worktree_path").Default(""),
		field.String("last_writer").GoType(enum.AgentRole("")).Default(""),
		field.Int("pr_number").Optional().Nillable(),
		field.String("head_sha").Default(""),
		field.Time("pushed_at").Optional().Nillable(),
		field.Int("verify_retries").Default(0),
		field.Int("fix_count").Default(0),
		field.Int("review_rounds").Default(0),
		field.String("merge_sha").Default(""),
		field.Time("workspace_cleaned_at").Optional().Nillable(),
		field.Time("finished_at").Optional().Nillable(),
	}
}

func (Task) Indexes() []ent.Index {
	return []ent.Index{
		// One non-terminal task per issue.
		index.Fields("repo", "issue_number").Unique().StorageKey("tasks_active_issue").
			Annotations(entsql.IndexWhere("state NOT IN ('completed', 'rejected', 'skipped', 'cancelled') AND is_del = false")),
		index.Fields("next_run_at"),
	}
}
