package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"dev_orchestrator/internal/ent"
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
	now := time.Now()
	create := func(state string) error {
		return db.Task.Create().SetRepo("o/r").SetIssueNumber(1).SetState(state).
			SetCreatedAt(now).SetUpdatedAt(now).Exec(ctx)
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
}

func TestJSONFieldsRoundTrip(t *testing.T) {
	ctx, db := context.Background(), open(t)
	want := types.IssueAnalysis{Summary: "s", AcceptanceCriteria: []string{"a"}}
	r, err := db.Requirement.Create().SetTaskID(1).SetVersion(1).SetAnalysis(want).
		SetCreatedAt(time.Now()).Save(ctx)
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
