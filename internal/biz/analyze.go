package biz

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"dev_orchestrator/internal/ai/llm"
	"dev_orchestrator/internal/ai/prompts"
	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/enum"
	"dev_orchestrator/internal/repo"
)

const duplicateCandidates = 100

type analyzeData struct {
	Repo       string
	Issue      *dto.Issue
	IssueText  string
	Candidates string
	Schema     string
	Previous   string
	Feedback   string
}

func (e *Engine) analyze(ctx context.Context, t *dto.Task) error {
	data, candidates, err := e.analyzeInput(ctx, t)
	if err != nil {
		return err
	}
	prompt, err := prompts.Render("analyze.md", data)
	if err != nil {
		return err
	}
	var a dto.IssueAnalysis
	purpose := "analyze"
	if data.Feedback != "" {
		purpose = "revise"
	}
	err = e.llm.Complete(ctx, "只输出 JSON。", prompt, func(b []byte) error {
		a = dto.IssueAnalysis{}
		if err := strictJSON(b, &a); err != nil {
			return err
		}
		return a.Validate(t.IssueNumber, candidates)
	}, e.recordLLM(ctx, t.ID, purpose))
	if err != nil {
		return err
	}
	return e.db.Tx(ctx, func(ctx context.Context) error {
		version := 1
		if prev, err := e.db.LatestRequirement(ctx, t.ID); err == nil {
			version = prev.Version + 1
		}
		err := e.db.CreateRequirement(ctx, dto.Requirement{TaskID: t.ID, Version: version, Analysis: a, Feedback: data.Feedback})
		if err != nil {
			return err
		}
		if e.cfg.Workflow.DuplicatePolicy == enum.DuplicateSkip && a.HasHighDuplicate() {
			return e.move(ctx, t, enum.TaskSkipped, nil)
		}
		return e.move(ctx, t, enum.TaskAwaitingRequirement, nil)
	})
}

func (e *Engine) analyzeInput(ctx context.Context, t *dto.Task) (analyzeData, []int, error) {
	is, err := e.db.Issue(ctx, t.Repo, t.IssueNumber)
	if err != nil {
		return analyzeData{}, nil, err
	}
	others, err := e.db.OtherIssues(ctx, t.Repo, t.IssueNumber, duplicateCandidates)
	if err != nil {
		return analyzeData{}, nil, err
	}
	var lines []string
	var numbers []int
	for _, o := range others {
		lines = append(lines, fmt.Sprintf("#%d [%s] %s", o.Number, o.State, o.Title))
		numbers = append(numbers, o.Number)
	}
	schema, err := prompts.Schema("issue_analysis.json")
	if err != nil {
		return analyzeData{}, nil, err
	}
	data := analyzeData{
		Repo: t.Repo, Issue: is, IssueText: issueText(is), Candidates: strings.Join(lines, "\n"),
		Schema: string(schema),
	}
	prev, err := e.db.LatestRequirement(ctx, t.ID)
	if errors.Is(err, repo.ErrNotFound) {
		return data, numbers, nil
	}
	if err != nil {
		return analyzeData{}, nil, err
	}
	// Re-entering analyzing after a requirement exists means the owner asked for a revision.
	fb, err := e.db.LatestApproval(ctx, t.ID, enum.ActReviseRequirement)
	if err != nil {
		return analyzeData{}, nil, fmt.Errorf("load revision feedback: %w", err)
	}
	raw, _ := json.MarshalIndent(prev.Analysis, "", "  ")
	data.Previous, data.Feedback = string(raw), fb.Input
	return data, numbers, nil
}

func issueText(is *dto.Issue) string {
	var b strings.Builder
	fmt.Fprintf(&b, "标题：%s\n作者：%s\n\n%s", is.Title, is.Author, is.Body)
	for _, c := range is.Comments {
		fmt.Fprintf(&b, "\n\n---\n评论 @%s：\n%s", c.Author, c.Body)
	}
	return b.String()
}

func (e *Engine) recordLLM(ctx context.Context, taskID int, purpose string) func(llm.Call) {
	return func(c llm.Call) {
		err := e.db.CreateLLMRequest(ctx, dto.LLMRequest{
			TaskID: taskID, Purpose: purpose, Provider: c.Provider, Model: c.Model, InputTokens: c.InputTokens,
			OutputTokens: c.OutputTokens, LatencyMs: c.Latency.Milliseconds(), Status: c.Status, Error: c.Err,
		})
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
