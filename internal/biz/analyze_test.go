package biz

import (
	"strings"
	"testing"

	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/enum"
)

// Our own status comments must not be fed back to the model as user input.
func TestIssueTextDropsOwnComments(t *testing.T) {
	is := &dto.Issue{Title: "t", Body: "b", Comments: []dto.Comment{
		{Author: "bot", Body: "已受理，开始开发。\n\n" + markerPrefix + "task:1:comment:accepted -->"},
		{Author: "bob", Body: "more detail"},
	}}
	got := issueText(is)
	if strings.Contains(got, "已受理") || !strings.Contains(got, "more detail") {
		t.Fatalf("got %q", got)
	}
}

func TestIssueTextShowsLabels(t *testing.T) {
	if got := issueText(&dto.Issue{Title: "t", Labels: []string{"bug", "ai-dev"}}); !strings.Contains(got, "bug, ai-dev") {
		t.Fatalf("labels missing: %q", got)
	}
}

// A pasted log must not push the prompt past the model's context window; the newest comments matter most.
func TestIssueTextKeepsNewestWithinBudget(t *testing.T) {
	is := &dto.Issue{Title: "t", Body: strings.Repeat("x", maxIssueRunes)}
	for range 20 {
		is.Comments = append(is.Comments, dto.Comment{Author: "a", Body: strings.Repeat("y", maxCommentRunes)})
	}
	is.Comments = append(is.Comments, dto.Comment{Author: "a", Body: "newest"})
	got := []rune(issueText(is))
	if len(got) > maxIssueRunes+200 || !strings.Contains(string(got), "newest") || !strings.Contains(string(got), "已截断") {
		t.Fatalf("len %d, newest kept %v", len(got), strings.Contains(string(got), "newest"))
	}
}

// Instructions go in the system message and issue data only in the user message, so injected text
// in the issue never sits next to the rules (spec §4.15).
func TestAnalyzeSeparatesInstructionsFromData(t *testing.T) {
	h := newHarness(t)
	h.e.syncAll(h.ctx)
	h.drain()
	h.expect(enum.TaskAwaitingRequirement)
	m := (*h.llmReqs)[0].Messages
	if len(m) != 2 || m[0].Role != "system" || m[1].Role != "user" {
		t.Fatalf("messages = %+v", m)
	}
	if !strings.Contains(m[0].Content, "JSON Schema") || strings.Contains(m[0].Content, "please") ||
		!strings.Contains(m[1].Content, "please") || strings.Contains(m[1].Content, "JSON Schema") {
		t.Fatalf("system = %q\nuser = %q", m[0].Content, m[1].Content)
	}
}
