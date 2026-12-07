package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/enum"
)

// fakeCLI writes a shell script that stands in for codex or claude.
func fakeCLI(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func request(t *testing.T, typ enum.AgentType, script string) Request {
	return Request{
		Provider: config.AgentProvider{Type: typ, Command: fakeCLI(t, script)},
		Role:     enum.RoleDevelopment,
		Dir:      t.TempDir(),
		Prompt:   "do it",
		Schema:   []byte(`{"type":"object"}`),
		LogPath:  filepath.Join(t.TempDir(), "logs", "run.log"),
		Timeout:  5 * time.Second,
	}
}

func TestCodexResultFromOutputFile(t *testing.T) {
	// codex writes the last message to the file after -o.
	req := request(t, "codex", `while [ "$1" != "-o" ]; do shift; done; cat > /dev/null; echo '{"status":"done"}' > "$2"; echo event-log`)
	res, err := Run(context.Background(), req)
	if err != nil || string(res.Output) != `{"status":"done"}` {
		t.Fatalf("output = %q, %v", res.Output, err)
	}
	if log, _ := os.ReadFile(req.LogPath); !strings.Contains(string(log), "event-log") {
		t.Fatalf("log = %q", log)
	}
}

func TestClaudeResultFromStructuredOutput(t *testing.T) {
	req := request(t, "claude", `cat > /dev/null; echo '{"type":"result","result":"ignored","structured_output":{"verdict":"pass"}}'`)
	res, err := Run(context.Background(), req)
	if err != nil || string(res.Output) != `{"verdict":"pass"}` {
		t.Fatalf("output = %q, %v", res.Output, err)
	}
}

func TestQuotaDetected(t *testing.T) {
	req := request(t, "claude", `echo "Error: usage limit reached"; exit 1`)
	res, err := Run(context.Background(), req)
	if err == nil || !res.Quota {
		t.Fatalf("quota = %v, err = %v", res.Quota, err)
	}
}

func TestTimeoutKillsProcess(t *testing.T) {
	req := request(t, "claude", `sleep 30`)
	req.Timeout = 200 * time.Millisecond
	start := time.Now()
	if _, err := Run(context.Background(), req); err == nil {
		t.Fatal("want timeout error")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("process not killed on timeout")
	}
}

func TestCancelledBeforeStartReturnsError(t *testing.T) {
	// Shutdown can cancel ctx before the CLI starts; there is no process to kill then.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Run(ctx, request(t, "claude", `cat > /dev/null`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestScrubEnv(t *testing.T) {
	in := []string{"HOME=/h", "PATH=/p", "GH_TOKEN=x", "GITHUB_TOKEN=x", "FEISHU_APP=x", "NPM_TOKEN=x",
		"OPENAI_API_KEY=x", "AWS_SECRET=x", "DB_PASSWORD=x", "LANG=C"}
	got := ScrubEnv(in)
	if !slices.Equal(got, []string{"HOME=/h", "PATH=/p", "LANG=C"}) {
		t.Fatalf("got %v", got)
	}
}

func TestArgsByRole(t *testing.T) {
	review := args(Request{Provider: config.AgentProvider{Type: "codex"}, Role: enum.RoleReview, Dir: "/w"}, "/s", "/o")
	if !slices.Contains(review, "read-only") {
		t.Fatalf("codex review must be read-only: %v", review)
	}
	dev := args(Request{Provider: config.AgentProvider{Type: "claude"}, Role: enum.RoleDevelopment, ConfigPath: "/c.yaml"}, "", "")
	if !slices.Contains(dev, "Read(//c.yaml)") || !slices.Contains(dev, "Bash(git push:*)") {
		t.Fatalf("claude dev must deny push and config read: %v", dev)
	}
}
