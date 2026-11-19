package workflow

import (
	"fmt"
	"strings"

	"dev_orchestrator/internal/ent"
)

// Card actions (spec §5.1).
const (
	actApproveRequirement = "approve_requirement"
	actReviseRequirement  = "revise_requirement"
	actPause              = "pause"
	actResume             = "resume"
	actReject             = "reject"
	actReopen             = "reopen"
	actAutoFix            = "auto_fix"
	actReReview           = "re_review"
	actTakeover           = "takeover"
	actApproveMerge       = "approve_merge"
	actRetry              = "retry"
	actContinue           = "continue"
)

var actionLabels = map[string]string{
	actApproveRequirement: "批准开发", actReviseRequirement: "提交修改意见", actPause: "暂缓",
	actResume: "恢复", actReject: "拒绝", actReopen: "重新发起", actAutoFix: "AI 自动修复",
	actReReview: "重新审核", actTakeover: "人工接管", actApproveMerge: "批准合并",
	actRetry: "重试", actContinue: "继续",
}

// Wait reasons of awaiting_decision.
const (
	waitAgentBlocked = "agent_blocked"
	waitVerifyFailed = "verify_failed"
	waitCIFailed     = "ci_failed"
	waitReviewFailed = "review_failed"
	waitBranchMoved  = "branch_moved"
	waitMergeBlocked = "merge_blocked"
	waitSecretLeak   = "secret_leak"
)

var waitLabels = map[string]string{
	waitAgentBlocked: "Agent 无法完成", waitVerifyFailed: "本地验证多次失败", waitCIFailed: "CI 失败",
	waitReviewFailed: "Review 未通过", waitBranchMoved: "远端分支被他人修改", waitMergeBlocked: "无法合并",
	waitSecretLeak: "改动中包含配置里的密钥，已拦截",
}

// CardAction is the value carried by every card button (spec §6.1).
type CardAction struct {
	TaskID int    `json:"t"`
	Action string `json:"a"`
	Rev    int    `json:"r"`
	SHA    string `json:"s,omitempty"`
}

func action(t *ent.Task, act string) map[string]any {
	v := CardAction{TaskID: t.ID, Action: act, Rev: t.Rev}
	if act == actApproveMerge {
		v.SHA = t.HeadSha
	}
	style := "default"
	switch act {
	case actApproveRequirement, actApproveMerge:
		style = "primary"
	case actReject:
		style = "danger"
	}
	return map[string]any{
		"tag": "button", "type": style, "text": plain(actionLabels[act]),
		"behaviors": []any{map[string]any{"type": "callback", "value": v}},
	}
}

func link(label, url string) map[string]any {
	return map[string]any{
		"tag": "button", "text": plain(label),
		"behaviors": []any{map[string]any{"type": "open_url", "default_url": url}},
	}
}

func plain(s string) map[string]any { return map[string]any{"tag": "plain_text", "content": s} }

func markdown(s string) map[string]any { return map[string]any{"tag": "markdown", "content": s} }

func simpleCard(title, color, body string, elements ...map[string]any) map[string]any {
	return newCard(title, color, append([]map[string]any{markdown(body)}, elements...))
}

func newCard(title, color string, elements []map[string]any) map[string]any {
	return map[string]any{
		"schema": "2.0",
		"header": map[string]any{"title": plain(title), "template": color},
		"body":   map[string]any{"elements": elements},
	}
}

func taskHeader(t *ent.Task, is *ent.Issue) string {
	return fmt.Sprintf("**%s** [#%d %s](%s)", t.Repo, t.IssueNumber, is.Title, is.HTMLURL)
}

func prURL(t *ent.Task) string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", t.Repo, deref(t.PrNumber))
}

func bullets(items []string) string {
	if len(items) == 0 {
		return "无"
	}
	return "- " + strings.Join(items, "\n- ")
}

func requirementCard(t *ent.Task, is *ent.Issue, req *ent.Requirement) map[string]any {
	a := req.Analysis
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n分类：%s　优先级：%s　需求版本：v%d\n\n**摘要**\n%s\n\n**需求**\n%s\n\n**验收标准**\n%s\n\n**风险**\n%s\n\n**不明确点**\n%s",
		taskHeader(t, is), a.Category, a.Priority, req.Version, a.Summary, a.Requirement,
		bullets(a.AcceptanceCriteria), bullets(a.Risks), bullets(a.UnclearPoints))
	if len(a.Duplicates) > 0 {
		b.WriteString("\n\n**⚠️ 疑似重复**")
		for _, d := range a.Duplicates {
			fmt.Fprintf(&b, "\n- #%d（%s）%s", d.Number, d.Confidence, d.Reason)
		}
	}
	form := map[string]any{
		"tag": "form", "name": "revise",
		"elements": []any{
			map[string]any{"tag": "input", "name": "feedback", "max_length": 2000, "placeholder": plain("填写修改意见")},
			withSubmit(action(t, actReviseRequirement)),
		},
	}
	return newCard("需求待确认", "blue", []map[string]any{
		markdown(b.String()), action(t, actApproveRequirement), form,
		action(t, actPause), action(t, actReject), link("查看 Issue", is.HTMLURL),
	})
}

func withSubmit(button map[string]any) map[string]any {
	button["name"] = "submit"
	button["form_action_type"] = "submit"
	return button
}

func reviewCard(t *ent.Task, head string, rv *ent.Review, maxFix int) map[string]any {
	var b strings.Builder
	b.WriteString(head)
	if t.PrNumber != nil {
		fmt.Fprintf(&b, "\nPR：[#%d](%s)", *t.PrNumber, prURL(t))
	}
	fmt.Fprintf(&b, "\nReview 轮次：%d　修复次数：%d/%d", t.ReviewRounds, t.FixCount, maxFix)
	if t.State == AwaitingDecision {
		fmt.Fprintf(&b, "\n\n**等待决策**：%s", waitLabels[t.WaitReason])
	}
	if rv != nil {
		writeReview(&b, rv)
	} else if t.LastError != "" {
		fmt.Fprintf(&b, "\n\n**详情**\n%s", clip(t.LastError))
	}
	title, color := "需要你决定", "orange"
	switch t.State {
	case AwaitingMerge:
		title, color = "Review 通过，待合并", "green"
	case Blocked:
		title = "Review 结论不确定"
	}
	elements := []map[string]any{markdown(b.String()), action(t, actAutoFix), action(t, actReReview), action(t, actTakeover)}
	if t.State == AwaitingMerge {
		elements = append(elements, action(t, actApproveMerge))
	}
	return newCard(title, color, elements)
}

func writeReview(b *strings.Builder, rv *ent.Review) {
	r := rv.Result
	fmt.Fprintf(b, "\nCI：%s　结论：**%s**　阻断问题：%d\n\n%s\n\n**需求覆盖**", rv.CiState, r.Verdict, rv.BlockingCount, r.Summary)
	for _, c := range r.Coverage {
		mark := "❌"
		if c.Met {
			mark = "✅"
		}
		fmt.Fprintf(b, "\n%s %s %s", mark, c.Criterion, c.Note)
	}
	for _, sev := range []string{"high", "medium", "low"} {
		for _, f := range r.Findings {
			if f.Severity == sev {
				fmt.Fprintf(b, "\n- [%s] %s（%s:%d）%s 建议：%s", sev, f.Title, f.File, f.Line, f.Detail, f.Suggestion)
			}
		}
	}
}

// resultCard replaces a clicked card so its buttons cannot be pressed again.
func resultCard(text string) map[string]any {
	return simpleCard("已处理", "grey", text)
}
