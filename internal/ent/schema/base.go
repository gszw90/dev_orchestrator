package schema

import (
	"context"
	"fmt"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/sql"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/mixin"

	gen "dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/hook"
	"dev_orchestrator/internal/ent/intercept"
)

// Base gives every table created_at / updated_at maintained by ent and a soft-delete flag:
// queries skip rows with is_del = true and Delete only sets the flag.
type Base struct{ mixin.Schema }

func (Base) Fields() []ent.Field {
	return []ent.Field{
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
		field.Bool("is_del").Default(false),
	}
}

type includeDeletedKey struct{}

// IncludeDeleted returns a context whose queries also see soft-deleted rows
// and whose deletes remove rows physically.
func IncludeDeleted(ctx context.Context) context.Context {
	return context.WithValue(ctx, includeDeletedKey{}, true)
}

func includeDeleted(ctx context.Context) bool {
	v, _ := ctx.Value(includeDeletedKey{}).(bool)
	return v
}

func (b Base) Interceptors() []ent.Interceptor {
	return []ent.Interceptor{
		intercept.TraverseFunc(func(ctx context.Context, q intercept.Query) error {
			if !includeDeleted(ctx) {
				b.notDeleted(q)
			}
			return nil
		}),
	}
}

func (b Base) Hooks() []ent.Hook {
	return []ent.Hook{
		hook.On(func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
				if includeDeleted(ctx) {
					return next.Mutate(ctx, m)
				}
				mx, ok := m.(interface {
					SetOp(ent.Op)
					Client() *gen.Client
					SetIsDel(bool)
					WhereP(...func(*sql.Selector))
				})
				if !ok {
					return nil, fmt.Errorf("unexpected mutation type %T", m)
				}
				b.notDeleted(mx)
				mx.SetOp(ent.OpUpdate)
				mx.SetIsDel(true)
				return mx.Client().Mutate(ctx, m)
			})
		}, ent.OpDeleteOne|ent.OpDelete),
	}
}

func (Base) notDeleted(w interface{ WhereP(...func(*sql.Selector)) }) {
	w.WhereP(sql.FieldEQ("is_del", false))
}
