package repo

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/schema"
	"dev_orchestrator/internal/ent/task"
	"dev_orchestrator/internal/enum"
)

func open(t *testing.T) *ent.Client {
	return openRepo(t).db
}

func openRepo(t *testing.T) *Repo {
	t.Helper()
	db, err := Open(context.Background(), sqlite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func sqlite(t *testing.T) config.DB {
	return config.DB{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "do.sql")}
}

func TestOpenIsIdempotent(t *testing.T) {
	cfg := sqlite(t)
	for range 2 {
		db, err := Open(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		db.Close()
	}
}

// A driver without a case in Open must fail at startup instead of opening the wrong database.
func TestOpenRejectsUnknownDriver(t *testing.T) {
	if _, err := Open(context.Background(), config.DB{Driver: "mysql", DSN: "u@/do"}); err == nil {
		t.Fatal("want error for unsupported driver")
	}
}

func TestOneActiveTaskPerIssue(t *testing.T) {
	ctx, db := context.Background(), open(t)
	create := func(state enum.TaskState) error {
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
	want := dto.IssueAnalysis{Summary: "s", AcceptanceCriteria: []string{"a"}}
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

func TestTxRollsBack(t *testing.T) {
	ctx, r := context.Background(), openRepo(t)
	err := r.Tx(ctx, func(ctx context.Context) error {
		if err := r.SetIssuesSince(ctx, "o/r", time.Now()); err != nil {
			return err
		}
		// A nested Tx and plain reads join the outer transaction instead of deadlocking.
		return r.Tx(ctx, func(ctx context.Context) error {
			if since, err := r.IssuesSince(ctx, "o/r"); err != nil || since == nil {
				t.Fatalf("write not visible inside tx: %v %v", since, err)
			}
			return context.Canceled
		})
	})
	if err != context.Canceled {
		t.Fatalf("err = %v", err)
	}
	if since, _ := r.IssuesSince(ctx, "o/r"); since != nil {
		t.Fatalf("cursor = %v, want rollback", since)
	}
}

func TestUpdateTaskGuardsStateAndRev(t *testing.T) {
	ctx, r := context.Background(), openRepo(t)
	if err := r.CreateTask(ctx, dto.Task{Repo: "o/r", IssueNumber: 1, State: enum.TaskAnalyzing}); err != nil {
		t.Fatal(err)
	}
	if err := r.CreateTask(ctx, dto.Task{Repo: "o/r", IssueNumber: 1, State: enum.TaskDeveloping}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("second active task: %v, want ErrDuplicate", err)
	}
	tk := must(r.IssueTasks(ctx, "o/r", 1))[0]
	if ok, err := r.UpdateTask(ctx, tk.ID, enum.TaskDeveloping, tk.Rev, dto.TaskPatch{AddRev: 1}); ok || err != nil {
		t.Fatalf("wrong state matched: %v %v", ok, err)
	}
	ok, err := r.UpdateTask(ctx, tk.ID, enum.TaskAnalyzing, tk.Rev, dto.TaskPatch{
		State: new(enum.TaskDeveloping), AddRev: 1, AddFixCount: 2, LastError: new("x"), NextRunAt: new(time.Now()),
	})
	if !ok || err != nil {
		t.Fatalf("update: %v %v", ok, err)
	}
	if ok, _ := r.UpdateTask(ctx, tk.ID, "", tk.Rev, dto.TaskPatch{ClearNextRunAt: true}); ok {
		t.Fatal("stale rev matched")
	}
	got := must(r.Task(ctx, tk.ID))
	if got.State != enum.TaskDeveloping || got.Rev != tk.Rev+1 || got.FixCount != 2 || got.LastError != "x" || got.NextRunAt == nil {
		t.Fatalf("got %+v", got)
	}
	if _, err := r.Task(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing task: %v, want ErrNotFound", err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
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
