package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

// SyncCursor is the incremental issue sync position of one repository.
type SyncCursor struct{ ent.Schema }

func (SyncCursor) Mixin() []ent.Mixin { return []ent.Mixin{Base{}} }

func (SyncCursor) Fields() []ent.Field {
	return []ent.Field{
		field.String("repo").Unique(),
		field.Time("issues_since"),
	}
}
