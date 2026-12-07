// Package agent runs the codex / claude CLIs non-interactively in a task worktree.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/enum"
)

// Request is one agent execution.
type Request struct {
	Provider   config.AgentProvider
	Role       enum.AgentRole
	Dir        string
	Prompt     string
	Schema     []byte
	LogPath    string
	Timeout    time.Duration
	ConfigPath string
}

// Result is the structured output; Quota is set when the subscription limit was hit.
type Result struct {
	Output json.RawMessage
	Quota  bool
}

var quotaPattern = regexp.MustCompile(`(?i)usage limit|rate limit|quota|limit reached`)

const outputTail = 64 << 10

// Run executes the agent and returns its structured output.
func Run(ctx context.Context, req Request) (Result, error) {
	tmp, err := os.MkdirTemp("", "agent-*")
	if err != nil {
		return Result{}, fmt.Errorf("agent temp dir: %w", err)
	}
	defer os.RemoveAll(tmp)
	schemaFile, resultFile := filepath.Join(tmp, "schema.json"), filepath.Join(tmp, "result.json")
	if err := os.WriteFile(schemaFile, req.Schema, 0o600); err != nil {
		return Result{}, fmt.Errorf("write schema: %w", err)
	}
	schemaArg := schemaFile // codex takes a file, claude takes the schema inline
	if req.Provider.Type == enum.AgentClaude {
		schemaArg = string(req.Schema)
	}

	out, runErr := execute(ctx, req, args(req, schemaArg, resultFile))
	if runErr != nil {
		return Result{Quota: quotaPattern.Match(out)}, runErr
	}
	if req.Provider.Type == enum.AgentCodex {
		raw, err := os.ReadFile(resultFile)
		if err != nil {
			return Result{}, fmt.Errorf("read codex result: %w", err)
		}
		return Result{Output: bytes.TrimSpace(raw)}, nil
	}
	return claudeResult(out)
}

func execute(ctx context.Context, req Request, argv []string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(req.LogPath), 0o700); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	log, err := os.Create(req.LogPath)
	if err != nil {
		return nil, fmt.Errorf("create agent log: %w", err)
	}
	defer log.Close()

	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, req.Provider.Command, argv...)
	cmd.Dir, cmd.Env = req.Dir, ScrubEnv(os.Environ())
	cmd.Stdin = strings.NewReader(req.Prompt)
	var out bytes.Buffer
	cmd.Stdout = io.MultiWriter(log, &out)
	cmd.Stderr = io.MultiWriter(log, &out)
	// Agents spawn shells and test runners; kill the whole group, not just the CLI.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	err = cmd.Run()
	tail := out.Bytes()[max(0, out.Len()-outputTail):]
	if ctx.Err() != nil {
		if cmd.Process != nil { // nil when ctx ended before the CLI started
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return tail, fmt.Errorf("agent %s: %w", req.Provider.Type, ctx.Err())
	}
	if err != nil {
		return tail, fmt.Errorf("agent %s: %w", req.Provider.Type, err)
	}
	return out.Bytes(), nil
}

func args(req Request, schema, result string) []string {
	if req.Provider.Type == enum.AgentCodex {
		sandbox := "workspace-write"
		if req.Role == enum.RoleReview {
			sandbox = "read-only"
		}
		return []string{"exec", "--cd", req.Dir, "--sandbox", sandbox, "--output-schema", schema, "-o", result, "--json", "-"}
	}
	a := []string{"-p", "--output-format", "json", "--json-schema", schema}
	if req.Role == enum.RoleReview {
		return append(a, "--disallowedTools", "Edit", "Write", "NotebookEdit",
			"--allowedTools", "Read", "Grep", "Glob", "Bash(git diff:*)", "Bash(git log:*)")
	}
	// "//" marks an absolute path in Claude Code permission rules.
	return append(a, "--permission-mode", "acceptEdits",
		"--disallowedTools", "Bash(git push:*)", "Bash(gh:*)", "Read(/"+req.ConfigPath+")")
}

func claudeResult(out []byte) (Result, error) {
	var resp struct {
		IsError          bool            `json:"is_error"`
		Result           string          `json:"result"`
		StructuredOutput json.RawMessage `json:"structured_output"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return Result{}, fmt.Errorf("parse claude output: %w", err)
	}
	if resp.IsError {
		return Result{Quota: quotaPattern.MatchString(resp.Result)}, errors.New("claude: " + resp.Result)
	}
	if len(resp.StructuredOutput) > 0 {
		return Result{Output: resp.StructuredOutput}, nil
	}
	return Result{Output: json.RawMessage(resp.Result)}, nil
}

var secretEnv = regexp.MustCompile(`^(GH_|GITHUB_|FEISHU_)|(_TOKEN|_API_KEY|_SECRET)$|PASSWORD`)

// ScrubEnv drops credentials so agents only keep their own CLI login.
func ScrubEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !secretEnv.MatchString(name) {
			out = append(out, kv)
		}
	}
	return out
}
