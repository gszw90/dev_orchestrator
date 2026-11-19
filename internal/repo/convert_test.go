package repo

import (
	"context"
	"reflect"
	"testing"
	"time"

	"dev_orchestrator/internal/dto"
	"dev_orchestrator/internal/enum"
)

// filled fails on any zero field: a dto field ent does not fill would silently stay empty.
func filled(t *testing.T, v any) {
	t.Helper()
	rv := reflect.ValueOf(v).Elem()
	for i := range rv.NumField() {
		if rv.Field(i).IsZero() {
			t.Errorf("%s.%s not copied from ent", rv.Type().Name(), rv.Type().Field(i).Name)
		}
	}
}

func TestReadsFillEveryDTOField(t *testing.T) {
	ctx, r := context.Background(), openRepo(t)
	db, now := r.db, time.Now()
	analysis := dto.IssueAnalysis{Summary: "s"}
	result := dto.ReviewResult{Verdict: enum.VerdictPass}

	tk := db.Task.Create().SetRepo("o/r").SetIssueNumber(1).SetState(enum.TaskDeveloping).SetRev(2).SetNextRunAt(now).
		SetAttempts(1).SetLastError("e").SetResumeState(enum.TaskReviewing).SetWaitReason(enum.WaitCIFailed).SetApprovedReqVersion(1).
		SetBranch("b").SetWorktreePath("p").SetLastWriter(enum.RoleFix).SetPrNumber(3).SetHeadSha("h").SetPushedAt(now).
		SetVerifyRetries(1).SetFixCount(1).SetReviewRounds(1).SetMergeSha("m").SetWorkspaceCleanedAt(now).
		SetFinishedAt(now).SaveX(ctx)
	filled(t, must(r.Task(ctx, tk.ID)))

	db.Issue.Create().SetRepo("o/r").SetNumber(1).SetTitle("t").SetBody("b").SetAuthor("a").SetState("open").
		SetLabels([]string{"l"}).SetComments([]dto.Comment{{Author: "a"}}).SetHTMLURL("u").SetGhUpdatedAt(now).
		SetSyncedAt(now).ExecX(ctx)
	filled(t, must(r.Issue(ctx, "o/r", 1)))

	db.Requirement.Create().SetTaskID(tk.ID).SetVersion(1).SetAnalysis(analysis).SetFeedback("f").ExecX(ctx)
	filled(t, must(r.LatestRequirement(ctx, tk.ID)))

	db.Approval.Create().SetTaskID(tk.ID).SetAction(enum.ActPause).SetOperatorOpenID("o").SetTaskRev(1).SetReqVersion(1).
		SetHeadSha("h").SetInput("i").ExecX(ctx)
	filled(t, must(r.LatestApproval(ctx, tk.ID, enum.ActPause)))

	db.AgentRun.Create().SetTaskID(tk.ID).SetRole(enum.RoleReview).SetAgent("claude").SetStatus(enum.RunSucceeded).
		SetResult("{}").SetLogPath("l").SetError("e").SetStartedAt(now).SetFinishedAt(now).ExecX(ctx)
	filled(t, must(r.LatestAgentRun(ctx, tk.ID, "", enum.RoleReview)))

	db.Review.Create().SetTaskID(tk.ID).SetRound(1).SetHeadSha("h").SetReqVersion(1).SetCiState(enum.CISuccess).
		SetVerdict(enum.VerdictPass).SetBlockingCount(1).SetResult(result).SetAgentRunID(1).ExecX(ctx)
	filled(t, must(r.LatestReview(ctx, tk.ID, "")))

	db.Outbox.Create().SetKind(enum.OutboxCard).SetDedupeKey("d").SetPayload("p").SetStatus(enum.OutboxPending).SetAttempts(1).
		SetNextAttemptAt(now.Add(-time.Second)).SetLastError("e").SetSentAt(now).ExecX(ctx)
	filled(t, must(r.DueOutbox(ctx, now, 1))[0])
}

func TestConvertReturnsErrorInsteadOfPanicking(t *testing.T) {
	if _, err := to[dto.Task](nil); err == nil {
		t.Fatal("converting nil must return an error")
	}
}
