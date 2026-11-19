package biz

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/enum"
	"dev_orchestrator/internal/repo"
)

const (
	markerPrefix   = "<!-- dev-orchestrator:"
	maxOutboxTries = 10
	errorSummary   = 500
)

type commentPayload struct {
	Repo  string `json:"repo"`
	Issue int    `json:"issue"`
	Body  string `json:"body"`
}

// enqueue writes a message in the caller's transaction; a repeated dedupe key is ignored.
func (e *Engine) enqueue(ctx context.Context, kind enum.OutboxKind, key string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	err = e.db.EnqueueOutbox(ctx, dto.Outbox{Kind: kind, DedupeKey: key, Payload: string(raw), NextAttemptAt: e.now()})
	if errors.Is(err, repo.ErrDuplicate) {
		return nil
	}
	return err
}

func (e *Engine) comment(ctx context.Context, t *dto.Task, event, text string) error {
	key := fmt.Sprintf("task:%d:comment:%s", t.ID, event)
	body := text + "\n\n" + markerPrefix + key + " -->"
	return e.enqueue(ctx, enum.OutboxComment, key, commentPayload{Repo: t.Repo, Issue: t.IssueNumber, Body: body})
}

func (e *Engine) text(ctx context.Context, t *dto.Task, event, text string) error {
	key := fmt.Sprintf("task:%d:text:%s:r%d", t.ID, event, t.Rev)
	return e.enqueue(ctx, enum.OutboxText, key, map[string]string{"text": text})
}

func (e *Engine) card(ctx context.Context, t *dto.Task, card map[string]any) error {
	key := fmt.Sprintf("task:%d:card:%s:r%d", t.ID, t.State, t.Rev)
	return e.enqueue(ctx, enum.OutboxCard, key, card)
}

// notify sends what the owner must see after t entered its current state.
func (e *Engine) notify(ctx context.Context, t *dto.Task) error {
	is, err := e.db.Issue(ctx, t.Repo, t.IssueNumber)
	if err != nil {
		return fmt.Errorf("load issue for card: %w", err)
	}
	head := taskHeader(t, is)
	switch t.State {
	case enum.TaskAwaitingRequirement:
		req, err := e.db.LatestRequirement(ctx, t.ID)
		if err != nil {
			return err
		}
		return e.card(ctx, t, requirementCard(t, is, req))
	case enum.TaskPaused:
		return e.card(ctx, t, simpleCard("需求已暂缓", "grey", head, action(t, enum.ActResume)))
	case enum.TaskRejected:
		return e.card(ctx, t, simpleCard("需求已拒绝", "grey", head, action(t, enum.ActReopen)))
	case enum.TaskCancelled:
		return e.card(ctx, t, simpleCard("任务已取消", "grey", head+"\n原因："+t.LastError, action(t, enum.ActReopen)))
	case enum.TaskSkipped:
		return e.text(ctx, t, "skipped", fmt.Sprintf("%s#%d 判定为重复 Issue，已自动跳过：%s", t.Repo, t.IssueNumber, is.HTMLURL))
	case enum.TaskAwaitingDecision, enum.TaskBlocked, enum.TaskAwaitingMerge:
		return e.decisionCard(ctx, t, head)
	case enum.TaskFailed:
		return e.card(ctx, t, simpleCard("任务失败", "red", head+"\n失败步骤："+string(t.ResumeState)+"\n"+clip(t.LastError), action(t, enum.ActRetry)))
	case enum.TaskQuotaPaused:
		return e.card(ctx, t, simpleCard("Agent 额度用尽，任务暂停", "orange", head+"\n暂停步骤："+string(t.ResumeState), action(t, enum.ActContinue)))
	case enum.TaskCompleted:
		msg := fmt.Sprintf("%s#%d 已完成：PR #%d 已合并。", t.Repo, t.IssueNumber, deref(t.PrNumber))
		if t.MergeSha == "" {
			msg = fmt.Sprintf("%s#%d 的 PR 已被人工处理，任务结束。", t.Repo, t.IssueNumber)
		}
		return e.text(ctx, t, "completed", msg)
	}
	return nil
}

func (e *Engine) decisionCard(ctx context.Context, t *dto.Task, head string) error {
	rv, err := e.db.LatestReview(ctx, t.ID, t.HeadSha)
	if err != nil && !errors.Is(err, repo.ErrNotFound) {
		return err
	}
	if t.State == enum.TaskAwaitingDecision && t.WaitReason != enum.WaitReviewFailed {
		rv = nil
	}
	return e.card(ctx, t, reviewCard(t, head, rv, e.cfg.Workflow.MaxFixAttempts))
}

// deliverOutbox sends due messages; failures back off and give up after maxOutboxTries.
func (e *Engine) deliverOutbox(ctx context.Context) {
	due, err := e.db.DueOutbox(ctx, e.now(), 20)
	if err != nil {
		slog.Error("query outbox", "err", err)
		return
	}
	for _, m := range due {
		e.deliver(ctx, m)
	}
}

func (e *Engine) deliver(ctx context.Context, m *dto.Outbox) {
	err := e.send(ctx, m)
	u := *m
	switch {
	case err == nil:
		u.Status, u.SentAt = enum.OutboxSent, new(e.now())
	case m.Attempts+1 >= maxOutboxTries:
		slog.Error("outbox message dead", "key", m.DedupeKey, "err", err)
		u.Status, u.Attempts, u.LastError = enum.OutboxDead, m.Attempts+1, err.Error()
	default:
		backoff := min(time.Duration(1<<(m.Attempts+1))*time.Second, 5*time.Minute)
		u.Attempts, u.LastError, u.NextAttemptAt = m.Attempts+1, err.Error(), e.now().Add(backoff)
	}
	if err := e.db.UpdateOutbox(ctx, u); err != nil {
		slog.Error("update outbox", "key", m.DedupeKey, "err", err)
	}
}

func (e *Engine) send(ctx context.Context, m *dto.Outbox) error {
	sum := sha1.Sum([]byte(m.DedupeKey))
	uuid := hex.EncodeToString(sum[:])[:32]
	switch m.Kind {
	case enum.OutboxCard:
		return e.fs.Send(ctx, "interactive", m.Payload, uuid)
	case enum.OutboxText:
		return e.fs.Send(ctx, "text", m.Payload, uuid)
	case enum.OutboxComment:
		var p commentPayload
		if err := json.Unmarshal([]byte(m.Payload), &p); err != nil {
			return err
		}
		return e.gh.CommentOnce(ctx, p.Repo, p.Issue, p.Body, markerPrefix+m.DedupeKey+" -->")
	}
	return fmt.Errorf("unknown outbox kind %q", m.Kind)
}

func clip(s string) string {
	if r := []rune(s); len(r) > errorSummary {
		return string(r[:errorSummary]) + "…"
	}
	return s
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
