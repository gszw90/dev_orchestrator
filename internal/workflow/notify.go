package workflow

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/issue"
	"dev_orchestrator/internal/ent/outbox"
	"dev_orchestrator/internal/ent/requirement"
	"dev_orchestrator/internal/ent/review"
)

// Outbox kinds (spec §3).
const (
	kindCard    = "feishu_card"
	kindText    = "feishu_text"
	kindComment = "github_comment"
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
func (e *Engine) enqueue(ctx context.Context, tx *ent.Tx, kind, key string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	now := e.now()
	err = tx.Outbox.Create().SetKind(kind).SetDedupeKey(key).SetPayload(string(raw)).
		SetNextAttemptAt(now).SetCreatedAt(now).Exec(ctx)
	if ent.IsConstraintError(err) {
		return nil
	}
	return err
}

func (e *Engine) comment(ctx context.Context, tx *ent.Tx, t *ent.Task, event, text string) error {
	key := fmt.Sprintf("task:%d:comment:%s", t.ID, event)
	body := text + "\n\n" + markerPrefix + key + " -->"
	return e.enqueue(ctx, tx, kindComment, key, commentPayload{Repo: t.Repo, Issue: t.IssueNumber, Body: body})
}

func (e *Engine) text(ctx context.Context, tx *ent.Tx, t *ent.Task, event, text string) error {
	key := fmt.Sprintf("task:%d:text:%s:r%d", t.ID, event, t.Rev)
	return e.enqueue(ctx, tx, kindText, key, map[string]string{"text": text})
}

func (e *Engine) card(ctx context.Context, tx *ent.Tx, t *ent.Task, card map[string]any) error {
	key := fmt.Sprintf("task:%d:card:%s:r%d", t.ID, t.State, t.Rev)
	return e.enqueue(ctx, tx, kindCard, key, card)
}

// notify sends what the owner must see after t entered its current state.
func (e *Engine) notify(ctx context.Context, tx *ent.Tx, t *ent.Task) error {
	is, err := tx.Issue.Query().Where(issue.Repo(t.Repo), issue.Number(t.IssueNumber)).Only(ctx)
	if err != nil {
		return fmt.Errorf("load issue for card: %w", err)
	}
	head := taskHeader(t, is)
	switch t.State {
	case AwaitingRequirement:
		req, err := latestRequirement(ctx, tx.Client(), t.ID)
		if err != nil {
			return err
		}
		return e.card(ctx, tx, t, requirementCard(t, is, req))
	case Paused:
		return e.card(ctx, tx, t, simpleCard("需求已暂缓", "grey", head, action(t, actResume)))
	case Rejected:
		return e.card(ctx, tx, t, simpleCard("需求已拒绝", "grey", head, action(t, actReopen)))
	case Cancelled:
		return e.card(ctx, tx, t, simpleCard("任务已取消", "grey", head+"\n原因："+t.LastError, action(t, actReopen)))
	case Skipped:
		return e.text(ctx, tx, t, "skipped", fmt.Sprintf("%s#%d 判定为重复 Issue，已自动跳过：%s", t.Repo, t.IssueNumber, is.HTMLURL))
	case AwaitingDecision, Blocked, AwaitingMerge:
		return e.decisionCard(ctx, tx, t, head)
	case Failed:
		return e.card(ctx, tx, t, simpleCard("任务失败", "red", head+"\n失败步骤："+t.ResumeState+"\n"+clip(t.LastError), action(t, actRetry)))
	case QuotaPaused:
		return e.card(ctx, tx, t, simpleCard("Agent 额度用尽，任务暂停", "orange", head+"\n暂停步骤："+t.ResumeState, action(t, actContinue)))
	case Completed:
		msg := fmt.Sprintf("%s#%d 已完成：PR #%d 已合并。", t.Repo, t.IssueNumber, deref(t.PrNumber))
		if t.MergeSha == "" {
			msg = fmt.Sprintf("%s#%d 的 PR 已被人工处理，任务结束。", t.Repo, t.IssueNumber)
		}
		return e.text(ctx, tx, t, "completed", msg)
	}
	return nil
}

func (e *Engine) decisionCard(ctx context.Context, tx *ent.Tx, t *ent.Task, head string) error {
	rv, err := tx.Review.Query().Where(review.TaskID(t.ID), review.HeadSha(t.HeadSha)).
		Order(ent.Desc(review.FieldRound)).First(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	if t.State == AwaitingDecision && t.WaitReason != waitReviewFailed {
		rv = nil
	}
	return e.card(ctx, tx, t, reviewCard(t, head, rv, e.cfg.Workflow.MaxFixAttempts))
}

func latestRequirement(ctx context.Context, db *ent.Client, taskID int) (*ent.Requirement, error) {
	r, err := db.Requirement.Query().Where(requirement.TaskID(taskID)).
		Order(ent.Desc(requirement.FieldVersion)).First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load requirement of task %d: %w", taskID, err)
	}
	return r, nil
}

// deliverOutbox sends due messages; failures back off and give up after maxOutboxTries.
func (e *Engine) deliverOutbox(ctx context.Context) {
	due, err := e.db.Outbox.Query().
		Where(outbox.Status("pending"), outbox.NextAttemptAtLTE(e.now())).
		Order(ent.Asc(outbox.FieldID)).Limit(20).All(ctx)
	if err != nil {
		slog.Error("query outbox", "err", err)
		return
	}
	for _, m := range due {
		e.deliver(ctx, m)
	}
}

func (e *Engine) deliver(ctx context.Context, m *ent.Outbox) {
	err := e.send(ctx, m)
	u := m.Update()
	switch {
	case err == nil:
		u.SetStatus("sent").SetSentAt(e.now())
	case m.Attempts+1 >= maxOutboxTries:
		slog.Error("outbox message dead", "key", m.DedupeKey, "err", err)
		u.SetStatus("dead").SetAttempts(m.Attempts + 1).SetLastError(err.Error())
	default:
		backoff := min(time.Duration(1<<(m.Attempts+1))*time.Second, 5*time.Minute)
		u.SetAttempts(m.Attempts + 1).SetLastError(err.Error()).SetNextAttemptAt(e.now().Add(backoff))
	}
	if err := u.Exec(ctx); err != nil {
		slog.Error("update outbox", "key", m.DedupeKey, "err", err)
	}
}

func (e *Engine) send(ctx context.Context, m *ent.Outbox) error {
	sum := sha1.Sum([]byte(m.DedupeKey))
	uuid := hex.EncodeToString(sum[:])[:32]
	switch m.Kind {
	case kindCard:
		return e.fs.Send(ctx, "interactive", m.Payload, uuid)
	case kindText:
		return e.fs.Send(ctx, "text", m.Payload, uuid)
	case kindComment:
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
