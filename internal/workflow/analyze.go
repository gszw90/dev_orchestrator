package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/approval"
	"dev_orchestrator/internal/ent/issue"
	"dev_orchestrator/internal/ent/requirement"
	"dev_orchestrator/internal/llm"
	"dev_orchestrator/internal/prompts"
	"dev_orchestrator/internal/types"
)

const duplicateCandidates = 100

type analyzeData struct {
	Repo       string
	Issue      *ent.Issue
	IssueText  string
	Candidates string
	Schema     string
	Previous   string
	Feedback   string
}

func (e *Engine) analyze(ctx context.Context, t *ent.Task) error {
	data, candidates, err := e.analyzeInput(ctx, t)
	if err != nil {
		return err
	}
	prompt, err := prompts.Render("analyze.md", data)
	if err != nil {
		return err
	}
	var a types.IssueAnalysis
	purpose := "analyze"
	if data.Feedback != "" {
		purpose = "revise"
	}
	err = e.llm.Complete(ctx, "只输出 JSON。", prompt, func(b []byte) error {
		a = types.IssueAnalysis{}
		if err := strictJSON(b, &a); err != nil {
			return err
		}
		return a.Validate(t.IssueNumber, candidates)
	}, e.recordLLM(ctx, t.ID, purpose))
	if err != nil {
		return err
	}
	return e.tx(ctx, func(tx *ent.Tx) error {
		version := 1
		if prev, err := latestRequirement(ctx, tx.Client(), t.ID); err == nil {
			version = prev.Version + 1
		}
		err := tx.Requirement.Create().SetTaskID(t.ID).SetVersion(version).SetAnalysis(a).
			SetFeedback(data.Feedback).SetCreatedAt(e.now()).Exec(ctx)
		if err != nil {
			return err
		}
		if e.cfg.Workflow.DuplicatePolicy == "skip" && a.HasHighDuplicate() {
			return e.move(ctx, tx, t, Skipped, nil)
		}
		return e.move(ctx, tx, t, AwaitingRequirement, nil)
	})
}

func (e *Engine) analyzeInput(ctx context.Context, t *ent.Task) (analyzeData, []int, error) {
	is, err := e.db.Issue.Query().Where(issue.Repo(t.Repo), issue.Number(t.IssueNumber)).Only(ctx)
	if err != nil {
		return analyzeData{}, nil, err
	}
	others, err := e.db.Issue.Query().Where(issue.Repo(t.Repo), issue.NumberNEQ(t.IssueNumber)).
		Order(ent.Desc(issue.FieldNumber)).Limit(duplicateCandidates).All(ctx)
	if err != nil {
		return analyzeData{}, nil, err
	}
	var lines []string
	var numbers []int
	for _, o := range others {
		lines = append(lines, fmt.Sprintf("#%d [%s] %s", o.Number, o.State, o.Title))
		numbers = append(numbers, o.Number)
	}
	data := analyzeData{
		Repo: t.Repo, Issue: is, IssueText: issueText(is), Candidates: strings.Join(lines, "\n"),
		Schema: string(prompts.Schema("issue_analysis.json")),
	}
	prev, err := e.db.Requirement.Query().Where(requirement.TaskID(t.ID)).Order(ent.Desc(requirement.FieldVersion)).First(ctx)
	if ent.IsNotFound(err) {
		return data, numbers, nil
	}
	if err != nil {
		return analyzeData{}, nil, err
	}
	// Re-entering analyzing after a requirement exists means the owner asked for a revision.
	fb, err := e.db.Approval.Query().Where(approval.TaskID(t.ID), approval.Action(actReviseRequirement)).
		Order(ent.Desc(approval.FieldID)).First(ctx)
	if err != nil {
		return analyzeData{}, nil, fmt.Errorf("load revision feedback: %w", err)
	}
	raw, _ := json.MarshalIndent(prev.Analysis, "", "  ")
	data.Previous, data.Feedback = string(raw), fb.Input
	return data, numbers, nil
}

func issueText(is *ent.Issue) string {
	var b strings.Builder
	fmt.Fprintf(&b, "标题：%s\n作者：%s\n\n%s", is.Title, is.Author, is.Body)
	for _, c := range is.Comments {
		fmt.Fprintf(&b, "\n\n---\n评论 @%s：\n%s", c.Author, c.Body)
	}
	return b.String()
}

func (e *Engine) recordLLM(ctx context.Context, taskID int, purpose string) func(llm.Call) {
	return func(c llm.Call) {
		err := e.db.LLMRequest.Create().SetTaskID(taskID).SetPurpose(purpose).SetProvider(c.Provider).
			SetModel(c.Model).SetNillableInputTokens(c.InputTokens).SetNillableOutputTokens(c.OutputTokens).
			SetLatencyMs(c.Latency.Milliseconds()).SetStatus(c.Status).SetError(c.Err).SetCreatedAt(e.now()).Exec(ctx)
		if err != nil {
			slog.Error("record llm request", "task", taskID, "err", err)
		}
	}
}

// strictJSON rejects unknown fields so schema drift shows up as invalid output.
func strictJSON(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}
