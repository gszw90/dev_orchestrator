package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/schema"
	"dev_orchestrator/internal/ent/task"
	"dev_orchestrator/internal/types"
)

func open(t *testing.T) *ent.Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "do.sql")
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestOpenIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "do.sql")
	for range 2 {
		db, err := Open(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		db.Close()
	}
}

func TestOneActiveTaskPerIssue(t *testing.T) {
	ctx, db := context.Background(), open(t)
	create := func(state string) error {
		return db.Task.Create().SetRepo("o/r").SetIssueNumber(1).SetState(state).Exec(ctx)
	}
	if err := create("cancelled"); err != nil {
		t.Fatal(err)
	}
	if err := create("analyzing"); err != nil {
		t.Fatalf("terminal task must not block a new one: %v", err)
	}
	if err := create("developing"); !ent.IsConstraintError(err) {
		t.Fatalf("second active task: got %v, want constraint error", err)
	}
	if _, err := db.Task.Delete().Where(task.State("analyzing")).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := create("developing"); err != nil {
		t.Fatalf("soft-deleted task must not block a new one: %v", err)
	}
}

func TestJSONFieldsRoundTrip(t *testing.T) {
	ctx, db := context.Background(), open(t)
	want := types.IssueAnalysis{Summary: "s", AcceptanceCriteria: []string{"a"}}
	r, err := db.Requirement.Create().SetTaskID(1).SetVersion(1).SetAnalysis(want).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.Requirement.Get(ctx, r.ID)
	if err != nil || got.Analysis.AcceptanceCriteria[0] != "a" || got.CreatedAt.IsZero() {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestWithTxRollsBack(t *testing.T) {
	ctx, db := context.Background(), open(t)
	err := WithTx(ctx, db, func(tx *ent.Tx) error {
		if err := tx.SyncCursor.Create().SetRepo("o/r").SetIssuesSince(time.Now()).Exec(ctx); err != nil {
			return err
		}
		return context.Canceled
	})
	if err != context.Canceled {
		t.Fatalf("err = %v", err)
	}
	if n := db.SyncCursor.Query().CountX(ctx); n != 0 {
		t.Fatalf("rows = %d, want rollback", n)
	}
}

func TestTimestampsAreMaintained(t *testing.T) {
	ctx, db := context.Background(), open(t)
	c, err := db.SyncCursor.Create().SetRepo("o/r").SetIssuesSince(time.Now()).Save(ctx)
	if err != nil || c.CreatedAt.IsZero() || c.UpdatedAt.IsZero() {
		t.Fatalf("timestamps not set: %+v %v", c, err)
	}
	time.Sleep(10 * time.Millisecond)
	u, err := c.Update().SetIssuesSince(time.Now()).Save(ctx)
	if err != nil || !u.UpdatedAt.After(c.UpdatedAt) || !u.CreatedAt.Equal(c.CreatedAt) {
		t.Fatalf("update: created %v -> %v, updated %v -> %v, %v", c.CreatedAt, u.CreatedAt, c.UpdatedAt, u.UpdatedAt, err)
	}
}

func TestDeleteIsSoft(t *testing.T) {
	ctx, db := context.Background(), open(t)
	c := db.SyncCursor.Create().SetRepo("o/r").SetIssuesSince(time.Now()).SaveX(ctx)
	if err := db.SyncCursor.DeleteOneID(c.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if n := db.SyncCursor.Query().CountX(ctx); n != 0 {
		t.Fatalf("deleted row still visible: %d", n)
	}
	all := db.SyncCursor.Query().AllX(schema.IncludeDeleted(ctx))
	if len(all) != 1 || !all[0].IsDel {
		t.Fatalf("row must remain with is_del=true: %+v", all)
	}
}

func TestDeleteNeverRemovesRows(t *testing.T) {
	ctx, db := context.Background(), open(t)
	db.SyncCursor.Create().SetRepo("o/r").SetIssuesSince(time.Now()).ExecX(ctx)
	if _, err := db.SyncCursor.Delete().Exec(schema.IncludeDeleted(ctx)); err != nil {
		t.Fatal(err)
	}
	all := db.SyncCursor.Query().AllX(schema.IncludeDeleted(ctx))
	if len(all) != 1 || !all[0].IsDel {
		t.Fatalf("delete must only set is_del: %+v", all)
	}
}
