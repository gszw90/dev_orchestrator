// Package biz drives tasks from issue intake to merge.
package biz

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"dev_orchestrator/internal/ai/llm"
	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/enum"
	"dev_orchestrator/internal/platform/feishu"
	"dev_orchestrator/internal/platform/github"
	"dev_orchestrator/internal/repo"
)

var terminal = []enum.TaskState{enum.TaskCompleted, enum.TaskRejected, enum.TaskSkipped, enum.TaskCancelled}

// agentStates need an agent slot before their step runs.
var agentStates = []enum.TaskState{enum.TaskDeveloping, enum.TaskReviewing, enum.TaskFixing}

const (
	tick        = 2 * time.Second
	maxAttempts = 5
)

// errStale means another event changed the task first; the step result is dropped.
var errStale = errors.New("task changed concurrently")

// Engine owns the scheduler, the running set and every state transition.
type Engine struct {
	cfg *config.Config
	db  *repo.Repo
	gh  *github.Client
	fs  *feishu.Client
	llm *llm.Client
	now func() time.Time

	mu      sync.Mutex
	running map[int]context.CancelFunc
	slots   chan struct{}
	wg      sync.WaitGroup
}

func New(cfg *config.Config, db *repo.Repo, gh *github.Client, fs *feishu.Client, lc *llm.Client) *Engine {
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
	due, err := e.db.DueTasks(ctx, e.now(), 50)
	if err != nil {
		slog.Error("query due tasks", "err", err)
		return
	}
	for _, t := range due {
		e.start(ctx, t)
	}
}

// start runs one step in its own goroutine unless the task is already running.
func (e *Engine) start(ctx context.Context, t *dto.Task) {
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
		// The due query may predate a step that just finished or backed off; rerunning it would repeat an agent run.
		cur, err := e.db.Task(stepCtx, t.ID)
		if err != nil {
			slog.Error("reload task", "task", t.ID, "err", err)
			return
		}
		if cur.Rev != t.Rev || cur.NextRunAt == nil || cur.NextRunAt.After(e.now()) {
			return
		}
		e.runStep(stepCtx, cur)
	})
}

func (e *Engine) runStep(ctx context.Context, t *dto.Task) {
	err := e.step(ctx, t)
	if err == nil || errors.Is(err, errStale) || ctx.Err() != nil {
		return
	}
	slog.Warn("step failed", "task", t.ID, "state", t.State, "attempt", t.Attempts+1, "err", err)
	if t.Attempts+1 > maxAttempts {
		err = e.move(ctx, t, enum.TaskFailed, func(p *dto.TaskPatch) {
			p.ResumeState = new(t.State)
			p.LastError = new(err.Error())
		})
	} else {
		backoff := min(time.Duration(math.Pow(2, float64(t.Attempts)))*10*time.Second, 10*time.Minute)
		_, err = e.db.UpdateTask(ctx, t.ID, "", t.Rev, dto.TaskPatch{
			NextRunAt: new(e.now().Add(backoff)), AddAttempts: 1, LastError: new(err.Error()),
		})
	}
	if err != nil && !errors.Is(err, errStale) {
		slog.Error("record step failure", "task", t.ID, "err", err)
	}
}

func (e *Engine) step(ctx context.Context, t *dto.Task) error {
	steps := map[enum.TaskState]func(context.Context, *dto.Task) error{
		enum.TaskAnalyzing:     e.analyze,
		enum.TaskDeveloping:    e.develop,
		enum.TaskVerifying:     e.verify,
		enum.TaskPublishing:    e.publish,
		enum.TaskCIPending:     e.checkCI,
		enum.TaskReviewing:     e.review,
		enum.TaskFixing:        e.fix,
		enum.TaskAwaitingMerge: e.watchHead,
		enum.TaskMerging:       e.merge,
		enum.TaskClosing:       e.close,
		enum.TaskManual:        e.watchManual,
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

// schedulable states have a step and are picked up by the scheduler.
func schedulable(state enum.TaskState) bool {
	return slices.Contains([]enum.TaskState{enum.TaskAnalyzing, enum.TaskDeveloping, enum.TaskVerifying, enum.TaskPublishing, enum.TaskCIPending, enum.TaskReviewing,
		enum.TaskFixing, enum.TaskAwaitingMerge, enum.TaskMerging, enum.TaskClosing, enum.TaskManual}, state)
}

// move is the only way to change a task's state: in one transaction it checks state+rev,
// bumps rev, records the transition and enqueues the notification for the new state.
func (e *Engine) move(ctx context.Context, t *dto.Task, to enum.TaskState, mut func(*dto.TaskPatch)) error {
	return e.db.Tx(ctx, func(ctx context.Context) error {
		now := e.now()
		p := dto.TaskPatch{State: new(to), AddRev: 1, Attempts: new(0), WaitReason: new(enum.WaitReason("")), ClearNextRunAt: true}
		if schedulable(to) {
			p.NextRunAt = new(now)
		}
		if slices.Contains(terminal, to) || to == enum.TaskFailed {
			p.FinishedAt = new(now)
		}
		if mut != nil {
			mut(&p)
		}
		ok, err := e.db.UpdateTask(ctx, t.ID, t.State, t.Rev, p)
		if err != nil {
			return fmt.Errorf("move task %d to %s: %w", t.ID, to, err)
		}
		if !ok {
			return errStale
		}
		err = e.db.CreateEvent(ctx, dto.Event{TaskID: t.ID, Kind: enum.EventTransition, FromState: t.State, ToState: to})
		if err != nil {
			return fmt.Errorf("record transition: %w", err)
		}
		moved, err := e.db.Task(ctx, t.ID)
		if err != nil {
			return err
		}
		return e.notify(ctx, moved)
	})
}

// reschedule sets the next poll time without a transition.
func (e *Engine) reschedule(ctx context.Context, t *dto.Task, after time.Duration) error {
	ok, err := e.db.UpdateTask(ctx, t.ID, "", t.Rev, dto.TaskPatch{NextRunAt: new(e.now().Add(after)), Attempts: new(0)})
	if err == nil && !ok {
		return errStale
	}
	return err
}

func (e *Engine) repo(t *dto.Task) config.Repo {
	r, _ := e.cfg.Repo(t.Repo) // step() already checked it exists
	return r
}
