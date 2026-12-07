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

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(body, "REPO", repo)), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadAppliesDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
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
	cases := map[string]struct{ old, new string }{
		"unknown driver":      {"driver: sqlite", "driver: mysql"},
		"fallback equals use": {"fallback: ollama", "fallback: deepseek"},
		"missing provider":    {"use: deepseek", "use: openai"},
		"bad role":            {"review: claude", "review: gemini"},
		"bad duration":        {"fix: 60m", "fix: soon"},
		"app auth":            {"auth: gh", "auth: app"},
		"bad repo name":       {"owner/project-a", "project-a"},
		"bad clean":           {"clean: retain", "clean: sometimes"},
		"missing owner":       {"owner_open_id: ou_1", "owner_open_id: ''"},
		"unknown field":       {"admission_label: ai-dev", "admission_label: ai-dev\n  surprise: 1"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, strings.Replace(validYAML, c.old, c.new, 1))); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestLoadResolvesRelativePaths(t *testing.T) {
	// Agents and git run in other directories, and the agent deny rule needs an absolute config path.
	body := strings.Replace(validYAML, "~/do/do.sql", ".data/do.sql", 1)
	path := writeConfig(t, strings.Replace(body, "local_path: REPO", "local_path: repo", 1))
	t.Chdir(filepath.Dir(path))
	wd, _ := os.Getwd()
	cfg, err := Load("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Path != filepath.Join(wd, "config.yaml") || cfg.DB.DSN != filepath.Join(wd, ".data/do.sql") {
		t.Fatalf("path = %q, dsn = %q", cfg.Path, cfg.DB.DSN)
	}
	if r := cfg.Repositories[0]; r.LocalPath != filepath.Join(wd, "repo") || r.WorktreePath != filepath.Join(wd, "repo/.worktree") {
		t.Fatalf("repo paths: %+v", r)
	}
}
