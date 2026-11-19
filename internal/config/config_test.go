package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const validYAML = `
db:
  driver: sqlite
  dsn: ~/do/do.sql
llm:
  use: deepseek
  fallback: ollama
  providers:
    deepseek: { protocol: openai, base_url: https://api.deepseek.com, api_key: sk-1, model: deepseek-chat }
    ollama:   { protocol: openai, base_url: http://127.0.0.1:11434/v1, model: qwen3:8b }
agents:
  providers:
    codex:  { type: codex }
    claude: { type: claude, command: /usr/local/bin/claude }
  roles: { development: codex, review: claude, fix: codex }
  timeouts: { development: 90m, review: 30m, fix: 60m }
repositories:
  - github: owner/project-a
    local_path: REPO
    base_branch: main
    clean: retain
workflow:
  admission_label: ai-dev
github:
  auth: gh
feishu:
  app_id: cli_1
  app_secret: s3cret
  chat_id: oc_1
  owner_open_id: ou_1
`

func writeConfig(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(body, "REPO", repo)), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadAppliesDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML, 0o600))
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if cfg.DB.DSN != filepath.Join(home, "do/do.sql") || cfg.DataDir() != filepath.Join(home, "do") {
		t.Fatalf("dsn not expanded: %q", cfg.DB.DSN)
	}
	repo := cfg.Repositories[0]
	if repo.WorktreePath != filepath.Join(repo.LocalPath, ".worktree") || repo.RetainDays != 7 {
		t.Fatalf("repo defaults: %+v", repo)
	}
	if cfg.Agents.Providers["codex"].Command != "codex" || cfg.Agents.MaxConcurrent != 1 {
		t.Fatalf("agent defaults: %+v", cfg.Agents)
	}
	if cfg.Workflow.CIAbsentGrace != 5*time.Minute || cfg.Workflow.MaxFixAttempts != 3 {
		t.Fatalf("workflow defaults: %+v", cfg.Workflow)
	}
	if got := cfg.Secrets(); len(got) != 2 {
		t.Fatalf("secrets = %v", got)
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	cases := map[string]struct {
		old, new string
		mode     os.FileMode
	}{
		"loose file mode":     {"", "", 0o644},
		"unknown driver":      {"driver: sqlite", "driver: mysql", 0o600},
		"fallback equals use": {"fallback: ollama", "fallback: deepseek", 0o600},
		"missing provider":    {"use: deepseek", "use: openai", 0o600},
		"bad role":            {"review: claude", "review: gemini", 0o600},
		"bad duration":        {"fix: 60m", "fix: soon", 0o600},
		"app auth":            {"auth: gh", "auth: app", 0o600},
		"bad repo name":       {"owner/project-a", "project-a", 0o600},
		"bad clean":           {"clean: retain", "clean: sometimes", 0o600},
		"missing owner":       {"owner_open_id: ou_1", "owner_open_id: ''", 0o600},
		"unknown field":       {"admission_label: ai-dev", "admission_label: ai-dev\n  surprise: 1", 0o600},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, strings.Replace(validYAML, c.old, c.new, 1), c.mode)); err == nil {
				t.Fatal("want error")
			}
		})
	}
}
