package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/enum"
)

// Issue is the local copy of a GitHub issue.
type Issue struct{ ent.Schema }

func (Issue) Mixin() []ent.Mixin { return []ent.Mixin{Base{}} }

func (Issue) Fields() []ent.Field {
	return []ent.Field{
		field.String("repo"),
		field.Int("number"),
		field.String("title"),
		field.Text("body").Default(""),
		field.String("author"),
		field.String("state").GoType(enum.IssueState("")),
		field.Strings("labels").Default([]string{}),
		field.JSON("comments", []dto.Comment{}).Default([]dto.Comment{}),
		field.String("html_url"),
		field.Time("gh_updated_at"),
		field.Time("synced_at"),
	}
}

func (Issue) Indexes() []ent.Index {
	return []ent.Index{index.Fields("repo", "number").Unique()}
}
