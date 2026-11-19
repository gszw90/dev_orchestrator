// Package workflow drives tasks from issue intake to merge.
package workflow

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/task"
	"dev_orchestrator/internal/feishu"
	"dev_orchestrator/internal/github"
	"dev_orchestrator/internal/llm"
	"dev_orchestrator/internal/store"
)

// Task states (spec §4.1).
const (
	Analyzing           = "analyzing"
	AwaitingRequirement = "awaiting_requirement"
	Paused              = "paused"
	Developing          = "developing"
	Verifying           = "verifying"
	Publishing          = "publishing"
	CIPending           = "ci_pending"
	Reviewing           = "reviewing"
	Fixing              = "fixing"
	AwaitingDecision    = "awaiting_decision"
	Blocked             = "blocked"
	AwaitingMerge       = "awaiting_merge"
	Merging             = "merging"
	Closing             = "closing"
	Manual              = "manual"
	QuotaPaused         = "quota_paused"
	Failed              = "failed"
	Completed           = "completed"
	Rejected            = "rejected"
	Skipped             = "skipped"
	Cancelled           = "cancelled"
)

var terminal = []string{Completed, Rejected, Skipped, Cancelled}

// agentStates need an agent slot before their step runs.
var agentStates = []string{Developing, Reviewing, Fixing}

const (
	tick        = 2 * time.Second
	maxAttempts = 5
)

// errStale means another event changed the task first; the step result is dropped.
var errStale = errors.New("task changed concurrently")

// Engine owns the scheduler, the running set and every state transition.
type Engine struct {
	cfg *config.Config
	db  *ent.Client
	gh  *github.Client
	fs  *feishu.Client
	llm *llm.Client
	now func() time.Time

	mu      sync.Mutex
	running map[int]context.CancelFunc
	slots   chan struct{}
	wg      sync.WaitGroup
}

func New(cfg *config.Config, db *ent.Client, gh *github.Client, fs *feishu.Client, lc *llm.Client) *Engine {
	return &Engine{
		cfg: cfg, db: db, gh: gh, fs: fs, llm: lc, now: time.Now,
		running: map[int]context.CancelFunc{},
		slots:   make(chan struct{}, cfg.Agents.MaxConcurrent),
	}
}

// Run starts the scheduler, issue sync, outbox sender and cleaner until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	loops := []struct {
		every time.Duration
		fn    func(context.Context)
	}{
		{tick, e.scheduleDue},
		{e.cfg.Workflow.IssuePollInterval, e.syncAll},
		{tick, e.deliverOutbox},
		{24 * time.Hour, e.cleanup},
	}
	for _, l := range loops {
		e.wg.Go(func() { every(ctx, l.every, l.fn) })
	}
	<-ctx.Done()
	e.wg.Wait()
}

func every(ctx context.Context, d time.Duration, fn func(context.Context)) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		fn(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (e *Engine) scheduleDue(ctx context.Context) {
	due, err := e.db.Task.Query().
		Where(task.NextRunAtNotNil(), task.NextRunAtLTE(e.now())).
		Order(ent.Asc(task.FieldNextRunAt)).Limit(50).All(ctx)
	if err != nil {
		slog.Error("query due tasks", "err", err)
		return
	}
	for _, t := range due {
		e.start(ctx, t)
	}
}

// start runs one step in its own goroutine unless the task is already running.
func (e *Engine) start(ctx context.Context, t *ent.Task) {
	needsSlot := slices.Contains(agentStates, t.State)
	if needsSlot {
		select {
		case e.slots <- struct{}{}:
		default:
			return
		}
	}
	e.mu.Lock()
	if _, busy := e.running[t.ID]; busy {
		e.mu.Unlock()
		if needsSlot {
			<-e.slots
		}
		return
	}
	stepCtx, cancel := context.WithCancel(ctx)
	e.running[t.ID] = cancel
	e.mu.Unlock()

	e.wg.Go(func() {
		defer func() {
			e.mu.Lock()
			delete(e.running, t.ID)
			e.mu.Unlock()
			cancel()
			if needsSlot {
				<-e.slots
			}
		}()
		e.runStep(stepCtx, t)
	})
}

func (e *Engine) runStep(ctx context.Context, t *ent.Task) {
	err := e.step(ctx, t)
	if err == nil || errors.Is(err, errStale) || ctx.Err() != nil {
		return
	}
	slog.Warn("step failed", "task", t.ID, "state", t.State, "attempt", t.Attempts+1, "err", err)
	if t.Attempts+1 > maxAttempts {
		err = e.tx(ctx, func(tx *ent.Tx) error {
			return e.move(ctx, tx, t, Failed, func(u *ent.TaskUpdate) {
				u.SetResumeState(t.State).SetLastError(err.Error())
			})
		})
	} else {
		backoff := min(time.Duration(math.Pow(2, float64(t.Attempts)))*10*time.Second, 10*time.Minute)
		_, err = e.db.Task.Update().Where(task.ID(t.ID), task.Rev(t.Rev)).
			SetNextRunAt(e.now().Add(backoff)).AddAttempts(1).SetLastError(err.Error()).
			SetUpdatedAt(e.now()).Save(ctx)
	}
	if err != nil && !errors.Is(err, errStale) {
		slog.Error("record step failure", "task", t.ID, "err", err)
	}
}

func (e *Engine) step(ctx context.Context, t *ent.Task) error {
	steps := map[string]func(context.Context, *ent.Task) error{
		Analyzing:     e.analyze,
		Developing:    e.develop,
		Verifying:     e.verify,
		Publishing:    e.publish,
		CIPending:     e.checkCI,
		Reviewing:     e.review,
		Fixing:        e.fix,
		AwaitingMerge: e.watchHead,
		Merging:       e.merge,
		Closing:       e.close,
		Manual:        e.watchManual,
	}
	fn, ok := steps[t.State]
	if !ok {
		return fmt.Errorf("state %s has no step", t.State)
	}
	if _, ok := e.cfg.Repo(t.Repo); !ok {
		return fmt.Errorf("repository %s is not configured on this machine", t.Repo)
	}
	return fn(ctx, t)
}

// cancelRun stops a running agent of the task, if any.
func (e *Engine) cancelRun(id int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if cancel, ok := e.running[id]; ok {
		cancel()
	}
}

func (e *Engine) tx(ctx context.Context, fn func(tx *ent.Tx) error) error {
	return store.WithTx(ctx, e.db, fn)
}

// schedulable states have a step and are picked up by the scheduler.
func schedulable(state string) bool {
	return slices.Contains([]string{Analyzing, Developing, Verifying, Publishing, CIPending, Reviewing,
		Fixing, AwaitingMerge, Merging, Closing, Manual}, state)
}

// move is the only way to change a task's state: it checks state+rev, bumps rev,
// records the transition and enqueues the notification for the new state.
func (e *Engine) move(ctx context.Context, tx *ent.Tx, t *ent.Task, to string, mut func(*ent.TaskUpdate)) error {
	now := e.now()
	u := tx.Task.Update().Where(task.ID(t.ID), task.State(t.State), task.Rev(t.Rev)).
		SetState(to).AddRev(1).SetAttempts(0).SetWaitReason("").SetUpdatedAt(now).ClearNextRunAt()
	if schedulable(to) {
		u.SetNextRunAt(now)
	}
	if slices.Contains(terminal, to) || to == Failed {
		u.SetFinishedAt(now)
	}
	if mut != nil {
		mut(u)
	}
	n, err := u.Save(ctx)
	if err != nil {
		return fmt.Errorf("move task %d to %s: %w", t.ID, to, err)
	}
	if n == 0 {
		return errStale
	}
	err = tx.Event.Create().SetTaskID(t.ID).SetKind("transition").SetFromState(t.State).SetToState(to).
		SetCreatedAt(now).Exec(ctx)
	if err != nil {
		return fmt.Errorf("record transition: %w", err)
	}
	moved, err := tx.Task.Get(ctx, t.ID)
	if err != nil {
		return err
	}
	return e.notify(ctx, tx, moved)
}

// reschedule sets the next poll time without a transition.
func (e *Engine) reschedule(ctx context.Context, t *ent.Task, after time.Duration) error {
	n, err := e.db.Task.Update().Where(task.ID(t.ID), task.Rev(t.Rev)).
		SetNextRunAt(e.now().Add(after)).SetAttempts(0).SetUpdatedAt(e.now()).Save(ctx)
	if err == nil && n == 0 {
		return errStale
	}
	return err
}

// commit runs one transition in its own transaction.
func (e *Engine) commit(ctx context.Context, t *ent.Task, to string, mut func(*ent.TaskUpdate)) error {
	return e.tx(ctx, func(tx *ent.Tx) error { return e.move(ctx, tx, t, to, mut) })
}

func (e *Engine) repo(t *ent.Task) config.Repo {
	r, _ := e.cfg.Repo(t.Repo) // step() already checked it exists
	return r
}
