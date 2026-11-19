package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/task"
	"dev_orchestrator/internal/feishu"
	"dev_orchestrator/internal/types"
)

// allowedFrom lists the states each card action may be applied in (spec §5.1).
var allowedFrom = map[string][]string{
	actApproveRequirement: {AwaitingRequirement},
	actReviseRequirement:  {AwaitingRequirement},
	actPause:              {AwaitingRequirement},
	actResume:             {Paused},
	actReject:             {AwaitingRequirement},
	actReopen:             {Rejected, Cancelled},
	actAutoFix:            {AwaitingDecision, Blocked, AwaitingMerge},
	actReReview:           {AwaitingDecision, Blocked, AwaitingMerge},
	actTakeover:           {AwaitingDecision, Blocked, AwaitingMerge},
	actApproveMerge:       {AwaitingMerge},
	actRetry:              {Failed},
	actContinue:           {QuotaPaused},
}

// refusal aborts the action transaction and is shown to the owner as a toast.
type refusal string

func (r refusal) Error() string { return string(r) }

const maxFeedback = 2000

// HandleAction applies one card click; it must answer within Feishu's 3 second limit.
func (e *Engine) HandleAction(ctx context.Context, a feishu.Action) feishu.Reply {
	if a.OpenID != e.cfg.Feishu.OwnerOpenID {
		return feishu.Reply{ToastType: "error", Toast: "无权限：只有本人可以操作"}
	}
	var v CardAction
	if err := json.Unmarshal(a.Value, &v); err != nil || v.TaskID <= 0 || v.Rev <= 0 || allowedFrom[v.Action] == nil {
		return feishu.Reply{ToastType: "error", Toast: "无效的卡片操作"}
	}
	feedback, _ := a.FormValue["feedback"].(string)
	var done string
	err := e.tx(ctx, func(tx *ent.Tx) error {
		var err error
		done, err = e.apply(ctx, tx, a, v, strings.TrimSpace(feedback))
		return err
	})
	var r refusal
	switch {
	case errors.As(err, &r):
		return feishu.Reply{ToastType: "warning", Toast: string(r)}
	case err != nil:
		slog.Error("card action", "task", v.TaskID, "action", v.Action, "err", err)
		return feishu.Reply{ToastType: "error", Toast: "处理失败，请稍后重试"}
	}
	return feishu.Reply{ToastType: "info", Toast: done, Card: resultCard(done)}
}

func (e *Engine) apply(ctx context.Context, tx *ent.Tx, a feishu.Action, v CardAction, feedback string) (string, error) {
	err := tx.Event.Create().SetTaskID(v.TaskID).SetKind("card_action").SetSourceID(a.EventID).
		SetDetail(map[string]any{"action": v.Action}).SetCreatedAt(e.now()).Exec(ctx)
	if ent.IsConstraintError(err) {
		return "", refusal("该操作已处理")
	}
	if err != nil {
		return "", err
	}
	t, err := tx.Task.Get(ctx, v.TaskID)
	if ent.IsNotFound(err) {
		return "", refusal("本机未找到该任务")
	}
	if err != nil {
		return "", err
	}
	if err := e.validate(t, v, feedback); err != nil {
		return "", err
	}
	err = tx.Approval.Create().SetTaskID(t.ID).SetAction(v.Action).SetOperatorOpenID(a.OpenID).
		SetTaskRev(t.Rev).SetNillableReqVersion(t.ApprovedReqVersion).SetHeadSha(v.SHA).SetInput(feedback).
		SetCreatedAt(e.now()).Exec(ctx)
	if err != nil {
		return "", err
	}
	if err := e.transitionFor(ctx, tx, t, v.Action); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s#%d：已%s", t.Repo, t.IssueNumber, actionLabels[v.Action]), nil
}

func (e *Engine) validate(t *ent.Task, v CardAction, feedback string) error {
	if _, ok := e.cfg.Repo(t.Repo); !ok {
		return refusal("本机未配置该仓库")
	}
	if t.Rev != v.Rev || !slices.Contains(allowedFrom[v.Action], t.State) {
		return refusal("卡片已过期")
	}
	switch v.Action {
	case actApproveMerge:
		if !types.IsSHA(v.SHA) || v.SHA != t.HeadSha {
			return refusal("卡片已过期：PR 已有新提交")
		}
	case actReviseRequirement:
		if feedback == "" || utf8.RuneCountInString(feedback) > maxFeedback {
			return refusal("请填写 1–2000 字的修改意见")
		}
	case actReReview, actAutoFix:
		if t.WorktreePath == "" {
			return refusal("还没有可修复或审核的代码")
		}
		if v.Action == actReReview && t.PrNumber == nil {
			return refusal("还没有 PR，无法审核")
		}
	}
	return nil
}

func (e *Engine) transitionFor(ctx context.Context, tx *ent.Tx, t *ent.Task, act string) error {
	switch act {
	case actApproveRequirement:
		req, err := latestRequirement(ctx, tx.Client(), t.ID)
		if err != nil {
			return err
		}
		if err := e.comment(ctx, tx, t, "accepted", "已受理，开始开发。"); err != nil {
			return err
		}
		return e.move(ctx, tx, t, Developing, func(u *ent.TaskUpdate) { u.SetApprovedReqVersion(req.Version) })
	case actReviseRequirement:
		return e.move(ctx, tx, t, Analyzing, nil)
	case actPause:
		return e.move(ctx, tx, t, Paused, nil)
	case actResume:
		return e.move(ctx, tx, t, AwaitingRequirement, nil)
	case actReject:
		return e.move(ctx, tx, t, Rejected, nil)
	case actReopen:
		return e.reopen(ctx, tx, t)
	case actAutoFix:
		// Owner-initiated fixes are not bound by max_fix_attempts.
		return e.move(ctx, tx, t, Fixing, func(u *ent.TaskUpdate) { u.AddFixCount(1) })
	case actReReview:
		return e.move(ctx, tx, t, Reviewing, func(u *ent.TaskUpdate) { u.AddReviewRounds(1) })
	case actTakeover:
		return e.move(ctx, tx, t, Manual, nil)
	case actApproveMerge:
		return e.move(ctx, tx, t, Merging, nil)
	}
	return e.move(ctx, tx, t, t.ResumeState, func(u *ent.TaskUpdate) { u.SetResumeState("") }) // retry, continue
}

func (e *Engine) reopen(ctx context.Context, tx *ent.Tx, t *ent.Task) error {
	active, err := tx.Task.Query().Where(task.Repo(t.Repo), task.IssueNumber(t.IssueNumber),
		task.StateNotIn(terminal...)).Exist(ctx)
	if err != nil {
		return err
	}
	if active {
		return refusal("该 Issue 已有进行中的任务")
	}
	return e.createTask(ctx, tx, t.Repo, t.IssueNumber)
}
