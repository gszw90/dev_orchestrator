package biz

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"dev_orchestrator/internal/ai/llm"
	"dev_orchestrator/internal/ai/prompts"
	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/enum"
	"dev_orchestrator/internal/repo"
)

const (
	duplicateCandidates = 100
	// Rune limits keep a pasted log from pushing the prompt past small context windows.
	maxBodyRunes    = 20000
	maxCommentRunes = 5000
	maxIssueRunes   = 40000
)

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
	system, err := prompts.Render("analyze_system.md", data)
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
	err = e.llm.Complete(ctx, system, prompt, func(b []byte) error {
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

// issueText is the issue as the model sees it: our own status comments are dropped, long texts are cut,
// and the newest comments win when the whole does not fit in maxIssueRunes.
func issueText(is *dto.Issue) string {
	var b strings.Builder
	fmt.Fprintf(&b, "标题：%s\n作者：%s\n", is.Title, is.Author)
	if len(is.Labels) > 0 {
		fmt.Fprintf(&b, "标签：%s\n", strings.Join(is.Labels, ", "))
	}
	fmt.Fprintf(&b, "\n%s", truncate(is.Body, maxBodyRunes))
	budget := maxIssueRunes - utf8.RuneCountInString(b.String())
	var comments []string
	omitted := false
	for _, c := range slices.Backward(is.Comments) {
		if strings.Contains(c.Body, markerPrefix) {
			continue
		}
		s := fmt.Sprintf("\n\n---\n评论 @%s：\n%s", c.Author, truncate(c.Body, maxCommentRunes))
		if budget -= utf8.RuneCountInString(s); budget < 0 {
			omitted = true
			break
		}
		comments = append(comments, s)
	}
	if omitted {
		b.WriteString("\n\n---\n（更早的评论过长，已截断省略）")
	}
	for _, s := range slices.Backward(comments) {
		b.WriteString(s)
	}
	return b.String()
}

// truncate cuts s to at most n runes, marking the cut.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "\n…（已截断）"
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
