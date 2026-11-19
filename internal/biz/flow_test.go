package biz

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"

	"dev_orchestrator/internal/ai/llm"
	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/ent"
	"dev_orchestrator/internal/ent/outbox"
	"dev_orchestrator/internal/ent/task"
	"dev_orchestrator/internal/platform/feishu"
	"dev_orchestrator/internal/platform/github"
	"dev_orchestrator/internal/repo"
)

const (
	owner    = "ou_owner"
	analysis = `{"category":"feature","priority":"p2","summary":"s","requirement":"add feature.txt",
"acceptance_criteria":["feature.txt exists"],"unclear_points":[],"risks":[],"duplicates":[]}`
	devAgent = `while [ "$1" != "-o" ]; do shift; done
cat > /dev/null
echo hello > feature.txt
echo '{"status":"done","summary":"added feature.txt","changes":[],"tests":{"ran":false,"command":"","passed":false,"output":""},"blocked_reason":""}' > "$2"`
	reviewAgent = `cat > /dev/null
echo '{"type":"result","is_error":false,"result":"","structured_output":{"verdict":"pass","summary":"ok","coverage":[{"criterion":"feature.txt exists","met":true,"note":""}],"findings":[]}}'`
)

// fakeGitHub keeps one issue and one PR in memory; PR heads are read from the bare remote.
type fakeGitHub struct {
	t        *testing.T
	remote   string
	mu       sync.Mutex
	issue    map[string]any
	prs      int
	merged   bool
	comments []string
	ci       string // check run conclusion; "" means success
}

func (f *fakeGitHub) branchSHA(branch string) string {
	out, _ := exec.Command("git", "-C", f.remote, "rev-parse", "--verify", "-q", "refs/heads/"+branch).Output()
	return strings.TrimSpace(string(out))
}

func (f *fakeGitHub) pr() map[string]any {
	return map[string]any{
		"number": 1, "state": "open", "draft": true, "node_id": "PR_1", "merged": f.merged, "mergeable": true,
		"merge_commit_sha": "m1", "head": map[string]any{"sha": f.branchSHA("ai/issue-1"), "ref": "ai/issue-1"},
		"base": map[string]any{"ref": "main"},
	}
}

func (f *fakeGitHub) handler() http.Handler {
	mux := http.NewServeMux()
	reply := func(pattern string, fn func(r *http.Request) any) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			json.NewEncoder(w).Encode(fn(r))
		})
	}
	reply("GET /repos/o/r/issues", func(*http.Request) any { return []any{f.issue} })
	reply("GET /repos/o/r/issues/1", func(*http.Request) any { return f.issue })
	reply("PATCH /repos/o/r/issues/1", func(*http.Request) any { f.issue["state"] = "closed"; return f.issue })
	reply("GET /repos/o/r/issues/1/comments", func(*http.Request) any {
		var out []any
		for _, c := range f.comments {
			out = append(out, map[string]any{"body": c})
		}
		return out
	})
	reply("POST /repos/o/r/issues/1/comments", func(r *http.Request) any {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		f.comments = append(f.comments, body["body"])
		return map[string]any{}
	})
	reply("GET /repos/o/r/pulls", func(*http.Request) any {
		if f.prs == 0 {
			return []any{}
		}
		return []any{f.pr()}
	})
	reply("POST /repos/o/r/pulls", func(*http.Request) any { f.prs++; return f.pr() })
	reply("GET /repos/o/r/pulls/1", func(*http.Request) any { return f.pr() })
	reply("PUT /repos/o/r/pulls/1/merge", func(r *http.Request) any {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["sha"] != f.branchSHA("ai/issue-1") {
			f.t.Errorf("merge sha %s is not the PR head", body["sha"])
		}
		f.merged = true
		return map[string]any{"sha": "m1", "merged": true}
	})
	reply("GET /repos/o/r/commits/{sha}/check-runs", func(*http.Request) any {
		conclusion := cmp.Or(f.ci, "success")
		return map[string]any{"total_count": 1, "check_runs": []any{map[string]any{"name": "ci", "status": "completed", "conclusion": conclusion}}}
	})
	reply("GET /repos/o/r/commits/{sha}/status", func(*http.Request) any { return map[string]any{"state": "success"} })
	reply("POST /graphql", func(*http.Request) any { return map[string]any{"data": map[string]any{}} })
	return mux
}

type harness struct {
	t       *testing.T
	ctx     context.Context
	e       *Engine
	db      *ent.Client
	gh      *fakeGitHub
	sent    *[]string
	local   string
	remote  string
	eventID int
}

func script(t *testing.T, body string) string {
	path := filepath.Join(t.TempDir(), "agent")
	os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755)
	return path
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func newHarness(t *testing.T) *harness {
	ctx := context.Background()
	dir := t.TempDir()
	remote, local := filepath.Join(dir, "remote.git"), filepath.Join(dir, "local")
	gitRun(t, dir, "init", "-q", "--bare", "-b", "main", remote)
	gitRun(t, dir, "clone", "-q", remote, local)
	gitRun(t, local, "config", "user.email", "t@t")
	gitRun(t, local, "config", "user.name", "t")
	gitRun(t, local, "commit", "-q", "--allow-empty", "-m", "init")
	gitRun(t, local, "push", "-q", "origin", "main")

	fgh := &fakeGitHub{t: t, remote: remote, issue: map[string]any{
		"number": 1, "title": "Add feature", "body": "please", "state": "open", "comments": 0,
		"labels": []any{map[string]any{"name": "ai-dev"}}, "user": map[string]any{"login": "bob"},
		"html_url": "https://github.com/o/r/issues/1", "updated_at": "2026-11-19T00:00:00Z",
	}}
	ghSrv := httptest.NewServer(fgh.handler())
	t.Cleanup(ghSrv.Close)

	var sent []string
	var sentMu sync.Mutex
	fsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "tenant_access_token") {
			w.Write([]byte(`{"code":0,"tenant_access_token":"tok","expire":7200}`))
			return
		}
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		sentMu.Lock()
		sent = append(sent, body["content"])
		sentMu.Unlock()
		w.Write([]byte(`{"code":0,"data":{}}`))
	}))
	t.Cleanup(fsSrv.Close)

	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": analysis}}}})
	}))
	t.Cleanup(llmSrv.Close)

	cfg := &config.Config{
		Path: filepath.Join(dir, "config.yaml"),
		DB:   config.DB{Driver: "sqlite", DSN: filepath.Join(dir, "data", "do.sql")},
		LLM:  config.LLM{Use: "fake", Timeout: 5 * time.Second, Providers: map[string]config.Provider{"fake": {Protocol: "openai", BaseURL: llmSrv.URL, Model: "m"}}},
		Agents: config.Agents{
			Providers: map[string]config.AgentProvider{
				"dev":    {Type: "codex", Command: script(t, devAgent)},
				"review": {Type: "claude", Command: script(t, reviewAgent)},
			},
			Roles:         config.Roles{Development: "dev", Review: "review", Fix: "dev"},
			MaxConcurrent: 1,
			Timeouts:      config.Timeouts{Development: 10 * time.Second, Review: 10 * time.Second, Fix: 10 * time.Second},
		},
		Repositories: []config.Repo{{GitHub: "o/r", LocalPath: local, WorktreePath: filepath.Join(dir, "wt"),
			Clean: "immediate", RetainDays: 7, BaseBranch: "main", TestCommand: "test -f feature.txt"}},
		Workflow: config.Workflow{AdmissionLabel: "ai-dev", DuplicatePolicy: "hint", MaxFixAttempts: 3, MaxReviewRounds: 3,
			MaxVerifyRetries: 2, TestTimeout: 10 * time.Second, CIPollInterval: time.Minute, CIAbsentGrace: 5 * time.Minute},
		Feishu: config.Feishu{AppID: "a", AppSecret: "secret-xyz", ChatID: "oc_1", OwnerOpenID: owner},
	}
	db, err := repo.Open(ctx, cfg.DB.DSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ghc, _ := github.New("tok", ghSrv.URL+"/")
	e := New(cfg, db, ghc, feishu.New(cfg.Feishu, lark.WithOpenBaseUrl(fsSrv.URL)), llm.New(cfg.LLM))
	return &harness{t: t, ctx: ctx, e: e, db: db, gh: fgh, sent: &sent, local: local, remote: remote}
}

// drain runs due steps until nothing is due.
func (h *harness) drain() {
	h.t.Helper()
	for range 30 {
		h.e.scheduleDue(h.ctx)
		h.e.wg.Wait()
		n := h.db.Task.Query().Where(task.NextRunAtNotNil(), task.NextRunAtLTE(h.e.now())).CountX(h.ctx)
		if n == 0 {
			return
		}
	}
	h.t.Fatal("tasks never settled")
}

func (h *harness) task() *ent.Task {
	h.t.Helper()
	return h.db.Task.Query().Order(ent.Desc(task.FieldID)).FirstX(h.ctx)
}

func (h *harness) expect(state string) *ent.Task {
	h.t.Helper()
	t := h.task()
	if t.State != state {
		h.t.Fatalf("state = %s, want %s (last_error: %s)", t.State, state, t.LastError)
	}
	return t
}

func (h *harness) click(t *ent.Task, act, openID string, extra map[string]any) feishu.Reply {
	h.eventID++
	v := CardAction{TaskID: t.ID, Action: act, Rev: t.Rev}
	if act == actApproveMerge {
		v.SHA = t.HeadSha
	}
	raw, _ := json.Marshal(v)
	return h.e.HandleAction(h.ctx, feishu.Action{EventID: fmt.Sprint("ev", h.eventID), OpenID: openID, Value: raw, FormValue: extra})
}

func TestHappyPathFromIssueToMerge(t *testing.T) {
	h := newHarness(t)
	h.e.syncAll(h.ctx)
	h.drain()
	tk := h.expect(AwaitingRequirement)

	if r := h.click(tk, actApproveRequirement, owner, nil); r.ToastType != "info" {
		t.Fatalf("approve: %+v", r)
	}
	h.drain()
	tk = h.expect(AwaitingMerge)
	if tk.PrNumber == nil || tk.HeadSha != h.gh.branchSHA("ai/issue-1") {
		t.Fatalf("pr/head not recorded: %+v", tk)
	}

	if r := h.click(tk, actApproveMerge, owner, nil); r.ToastType != "info" {
		t.Fatalf("merge: %+v", r)
	}
	h.drain()
	tk = h.expect(Completed)
	if h.gh.issue["state"] != "closed" || !h.gh.merged || h.gh.prs != 1 {
		t.Fatalf("github state: issue=%v merged=%v prs=%d", h.gh.issue["state"], h.gh.merged, h.gh.prs)
	}
	if _, err := os.Stat(tk.WorktreePath); !os.IsNotExist(err) || tk.WorkspaceCleanedAt == nil {
		t.Fatal("immediate clean policy must remove the worktree")
	}

	h.e.deliverOutbox(h.ctx)
	h.e.deliverOutbox(h.ctx) // a second pass must not resend
	if bad := h.db.Outbox.Query().Where(outbox.StatusNEQ("sent")).AllX(h.ctx); len(bad) != 0 {
		t.Fatalf("not sent: %s: %s", bad[0].DedupeKey, bad[0].LastError)
	}
	if len(h.gh.comments) != 3 {
		t.Fatalf("comments = %q, want accepted, pr_created, merged", h.gh.comments)
	}
	if len(*h.sent) < 3 {
		t.Fatalf("feishu messages = %d", len(*h.sent))
	}
}

func TestPublishIsIdempotentAfterCrash(t *testing.T) {
	h := newHarness(t)
	h.e.syncAll(h.ctx)
	h.drain()
	h.click(h.task(), actApproveRequirement, owner, nil)
	h.drain()
	tk := h.expect(AwaitingMerge)
	head := tk.HeadSha

	// Simulate a crash after push and PR creation but before the state was saved.
	h.db.Task.UpdateOneID(tk.ID).SetState(Publishing).SetNextRunAt(h.e.now()).ExecX(h.ctx)
	h.drain()
	tk = h.expect(AwaitingMerge)
	if h.gh.prs != 1 || tk.HeadSha != head || h.gh.branchSHA("ai/issue-1") != head {
		t.Fatalf("re-run published again: prs=%d head=%s", h.gh.prs, tk.HeadSha)
	}
}

func TestCardActionGuards(t *testing.T) {
	h := newHarness(t)
	h.e.syncAll(h.ctx)
	h.drain()
	tk := h.expect(AwaitingRequirement)

	if r := h.click(tk, actApproveRequirement, "ou_stranger", nil); r.Toast != "无权限：只有本人可以操作" {
		t.Fatalf("stranger: %+v", r)
	}
	stale := *tk
	stale.Rev--
	if r := h.click(&stale, actApproveRequirement, owner, nil); r.Toast != "卡片已过期" {
		t.Fatalf("stale rev: %+v", r)
	}
	if r := h.click(tk, actReviseRequirement, owner, nil); !strings.Contains(r.Toast, "修改意见") {
		t.Fatalf("empty feedback: %+v", r)
	}
	if r := h.click(tk, actPause, owner, nil); r.ToastType != "info" {
		t.Fatalf("pause: %+v", r)
	}
	// Feishu redelivers the same event id.
	h.eventID--
	if r := h.click(tk, actPause, owner, nil); r.Toast != "该操作已处理" {
		t.Fatalf("redelivery: %+v", r)
	}
	h.expect(Paused)
}

func TestReviseCreatesNewRequirementVersion(t *testing.T) {
	h := newHarness(t)
	h.e.syncAll(h.ctx)
	h.drain()
	tk := h.expect(AwaitingRequirement)
	if r := h.click(tk, actReviseRequirement, owner, map[string]any{"feedback": "也要写文档"}); r.ToastType != "info" {
		t.Fatalf("revise: %+v", r)
	}
	h.drain()
	tk = h.expect(AwaitingRequirement)
	req, _ := latestRequirement(h.ctx, h.db, tk.ID)
	if req.Version != 2 || req.Feedback != "也要写文档" {
		t.Fatalf("requirement = v%d %q", req.Version, req.Feedback)
	}
}

func TestLabelRemovalCancels(t *testing.T) {
	h := newHarness(t)
	h.e.syncAll(h.ctx)
	h.drain()
	h.expect(AwaitingRequirement)
	h.gh.issue["labels"] = []any{}
	h.gh.issue["updated_at"] = "2026-11-19T01:00:00Z"
	h.e.syncAll(h.ctx)
	tk := h.expect(Cancelled)
	if tk.LastError != "准入标签已移除" {
		t.Fatalf("reason = %q", tk.LastError)
	}
	// Labelling again must not auto-create a new task; reopen is the owner's call.
	h.gh.issue["labels"] = []any{map[string]any{"name": "ai-dev"}}
	h.gh.issue["updated_at"] = "2026-11-19T02:00:00Z"
	h.e.syncAll(h.ctx)
	h.expect(Cancelled)
	if r := h.click(tk, actReopen, owner, nil); r.ToastType != "info" {
		t.Fatalf("reopen: %+v", r)
	}
	h.expect(Analyzing)
}

func TestSecretInDiffIsBlocked(t *testing.T) {
	h := newHarness(t)
	leak := strings.Replace(devAgent, "echo hello > feature.txt", "echo secret-xyz > feature.txt", 1)
	h.e.cfg.Agents.Providers["dev"] = config.AgentProvider{Type: "codex", Command: script(t, leak)}
	h.e.syncAll(h.ctx)
	h.drain()
	h.click(h.task(), actApproveRequirement, owner, nil)
	h.drain()
	tk := h.expect(AwaitingDecision)
	if tk.WaitReason != waitSecretLeak || h.gh.branchSHA("ai/issue-1") != "" {
		t.Fatalf("wait=%s pushed=%s", tk.WaitReason, h.gh.branchSHA("ai/issue-1"))
	}
}

// failOnce answers fail on the first review and pass afterwards.
func failOnce(t *testing.T) string {
	flag := filepath.Join(t.TempDir(), "reviewed")
	fail := strings.NewReplacer(`"verdict":"pass"`, `"verdict":"fail"`, `"findings":[]`,
		`"findings":[{"severity":"high","blocking":true,"title":"t","detail":"d","file":"f","line":1,"suggestion":"s"}]`).Replace(reviewAgent)
	return script(t, fmt.Sprintf("if [ -f %[1]s ]; then\n%[2]s\nelse\ntouch %[1]s\n%[3]s\nfi", flag, reviewAgent, fail))
}

func (h *harness) approveRequirement() {
	h.e.syncAll(h.ctx)
	h.drain()
	h.click(h.expect(AwaitingRequirement), actApproveRequirement, owner, nil)
	h.drain()
}

func TestReviewFailureAutoFixes(t *testing.T) {
	h := newHarness(t)
	h.e.cfg.Workflow.AutoFix = true
	h.e.cfg.Agents.Providers["review"] = config.AgentProvider{Type: "claude", Command: failOnce(t)}
	h.approveRequirement()
	tk := h.expect(AwaitingMerge)
	if tk.FixCount != 1 || tk.ReviewRounds != 2 {
		t.Fatalf("fix_count=%d review_rounds=%d", tk.FixCount, tk.ReviewRounds)
	}
}

func TestReviewFailureWaitsForOwnerWithoutAutoFix(t *testing.T) {
	h := newHarness(t)
	h.e.cfg.Agents.Providers["review"] = config.AgentProvider{Type: "claude", Command: failOnce(t)}
	h.approveRequirement()
	tk := h.expect(AwaitingDecision)
	if tk.WaitReason != waitReviewFailed {
		t.Fatalf("wait = %s", tk.WaitReason)
	}
	if r := h.click(tk, actApproveMerge, owner, nil); r.Toast != "卡片已过期" {
		t.Fatalf("merge must not be allowed: %+v", r)
	}
	h.click(tk, actReReview, owner, nil)
	h.drain()
	h.expect(AwaitingMerge)
}

func TestCIFailureThenOwnerFix(t *testing.T) {
	h := newHarness(t)
	h.gh.ci = "failure"
	h.approveRequirement()
	tk := h.expect(AwaitingDecision)
	if tk.WaitReason != waitCIFailed || !strings.Contains(tk.LastError, "ci: failure") {
		t.Fatalf("wait=%s err=%q", tk.WaitReason, tk.LastError)
	}
	h.gh.ci = ""
	h.click(tk, actAutoFix, owner, nil)
	h.drain()
	h.expect(AwaitingMerge)
}

func TestQuotaPausesUntilContinue(t *testing.T) {
	h := newHarness(t)
	dev := h.e.cfg.Agents.Providers["dev"]
	h.e.cfg.Agents.Providers["dev"] = config.AgentProvider{Type: "codex", Command: script(t, `echo "usage limit reached"; exit 1`)}
	h.approveRequirement()
	tk := h.expect(QuotaPaused)
	if tk.ResumeState != Developing {
		t.Fatalf("resume = %s", tk.ResumeState)
	}
	h.e.cfg.Agents.Providers["dev"] = dev
	h.click(tk, actContinue, owner, nil)
	h.drain()
	h.expect(AwaitingMerge)
}

func TestTakeoverCompletesWhenPRClosedByHand(t *testing.T) {
	h := newHarness(t)
	h.gh.ci = "failure"
	h.approveRequirement()
	h.click(h.expect(AwaitingDecision), actTakeover, owner, nil)
	h.drain()
	h.expect(Manual)
	h.gh.mu.Lock()
	h.gh.merged = true
	h.gh.mu.Unlock()
	h.e.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	h.drain()
	tk := h.expect(Completed)
	if tk.WorkspaceCleanedAt == nil {
		t.Fatal("immediate policy must clean after a manual merge")
	}
}
