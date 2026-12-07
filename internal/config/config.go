// Package config loads and validates the single YAML configuration file.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"dev_orchestrator/internal/enum"
)

// Config is the whole program configuration.
type Config struct {
	Path         string   `yaml:"-"`
	DB           DB       `yaml:"db"`
	LLM          LLM      `yaml:"llm"`
	Agents       Agents   `yaml:"agents"`
	Repositories []Repo   `yaml:"repositories"`
	Workflow     Workflow `yaml:"workflow"`
	GitHub       GitHub   `yaml:"github"`
	Feishu       Feishu   `yaml:"feishu"`
}

type DB struct {
	Driver enum.DBDriver `yaml:"driver"`
	DSN    string        `yaml:"dsn"`
}

type LLM struct {
	Use        string              `yaml:"use"`
	Fallback   string              `yaml:"fallback"`
	Timeout    time.Duration       `yaml:"timeout"`
	MaxRetries int                 `yaml:"max_retries"`
	Providers  map[string]Provider `yaml:"providers"`
}

type Provider struct {
	Protocol enum.LLMProtocol `yaml:"protocol"`
	BaseURL  string           `yaml:"base_url"`
	APIKey   string           `yaml:"api_key"`
	Model    string           `yaml:"model"`
}

type Agents struct {
	Providers     map[string]AgentProvider `yaml:"providers"`
	Roles         Roles                    `yaml:"roles"`
	MaxConcurrent int                      `yaml:"max_concurrent"`
	Timeouts      Timeouts                 `yaml:"timeouts"`
}

type AgentProvider struct {
	Type    enum.AgentType `yaml:"type"`
	Command string         `yaml:"command"`
}

// Roles maps each agent role to a key of Agents.Providers.
type Roles struct {
	Development string `yaml:"development"`
	Review      string `yaml:"review"`
	Fix         string `yaml:"fix"`
}

type Timeouts struct {
	Development time.Duration `yaml:"development"`
	Review      time.Duration `yaml:"review"`
	Fix         time.Duration `yaml:"fix"`
}

type Repo struct {
	GitHub         string           `yaml:"github"`
	LocalPath      string           `yaml:"local_path"`
	WorktreePath   string           `yaml:"worktree_path"`
	Clean          enum.CleanPolicy `yaml:"clean"`
	RetainDays     int              `yaml:"retain_days"`
	BaseBranch     string           `yaml:"base_branch"`
	TestCommand    string           `yaml:"test_command"`
	ProtectedPaths []string         `yaml:"protected_paths"`
}

type Workflow struct {
	AdmissionLabel        string               `yaml:"admission_label"`
	DuplicatePolicy       enum.DuplicatePolicy `yaml:"duplicate_policy"`
	AutoFix               bool                 `yaml:"auto_fix"`
	MaxFixAttempts        int                  `yaml:"max_fix_attempts"`
	MaxReviewRounds       int                  `yaml:"max_review_rounds"`
	MaxVerifyRetries      int                  `yaml:"max_verify_retries"`
	TestTimeout           time.Duration        `yaml:"test_timeout"`
	IssuePollInterval     time.Duration        `yaml:"issue_poll_interval"`
	CIPollInterval        time.Duration        `yaml:"ci_poll_interval"`
	CIAbsentGrace         time.Duration        `yaml:"ci_absent_grace"`
	DefaultProtectedPaths []string             `yaml:"default_protected_paths"`
}

type GitHub struct {
	Auth enum.GitHubAuth `yaml:"auth"`
}

type Feishu struct {
	AppID       string `yaml:"app_id"`
	AppSecret   string `yaml:"app_secret"`
	ChatID      string `yaml:"chat_id"`
	OwnerOpenID string `yaml:"owner_open_id"`
}

// DefaultPath is used when -config is not given.
const DefaultPath = "./etc/config.yaml"

func defaults() Config {
	return Config{
		DB:  DB{Driver: enum.DriverSQLite, DSN: "./.data/do.sql"},
		LLM: LLM{Timeout: 120 * time.Second, MaxRetries: 2},
		Agents: Agents{
			MaxConcurrent: 1,
			Timeouts:      Timeouts{Development: 90 * time.Minute, Review: 30 * time.Minute, Fix: 60 * time.Minute},
		},
		Workflow: Workflow{
			DuplicatePolicy:       enum.DuplicateHint,
			MaxFixAttempts:        3,
			MaxReviewRounds:       3,
			MaxVerifyRetries:      2,
			TestTimeout:           20 * time.Minute,
			IssuePollInterval:     120 * time.Second,
			CIPollInterval:        60 * time.Second,
			CIAbsentGrace:         5 * time.Minute,
			DefaultProtectedPaths: []string{".github/workflows/**", ".github/actions/**"},
		},
		GitHub: GitHub{Auth: enum.AuthGH},
	}
}

// Load reads, expands, defaults and validates the config file.
func Load(path string) (*Config, error) {
	path = absPath(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	cfg := defaults()
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	cfg.Path = path
	cfg.fill()
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	return &cfg, nil
}

func (c *Config) fill() {
	c.DB.DSN = absPath(c.DB.DSN)
	for name, p := range c.Agents.Providers {
		if p.Command == "" {
			p.Command = string(p.Type) // the CLI is named after its type
		}
		c.Agents.Providers[name] = p
	}
	for i := range c.Repositories {
		r := &c.Repositories[i]
		r.LocalPath = absPath(r.LocalPath)
		r.WorktreePath = absPath(r.WorktreePath)
		if r.WorktreePath == "" {
			r.WorktreePath = filepath.Join(r.LocalPath, ".worktree")
		}
		if r.Clean == "" {
			r.Clean = enum.CleanNone
		}
		if r.RetainDays == 0 {
			r.RetainDays = 7
		}
	}
}

var repoPattern = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)

func (c *Config) validate() error {
	return errors.Join(c.validateCore(), c.validateAgents(), c.validateRepos())
}

func (c *Config) validateCore() error {
	var errs []error
	if c.DB.Driver != enum.DriverSQLite {
		errs = append(errs, fmt.Errorf("db.driver %q not supported", c.DB.Driver))
	}
	if _, ok := c.LLM.Providers[c.LLM.Use]; !ok {
		errs = append(errs, fmt.Errorf("llm.use %q is not a provider", c.LLM.Use))
	}
	if c.LLM.Fallback != "" {
		if _, ok := c.LLM.Providers[c.LLM.Fallback]; !ok || c.LLM.Fallback == c.LLM.Use {
			errs = append(errs, fmt.Errorf("llm.fallback %q must be another provider", c.LLM.Fallback))
		}
	}
	for name, p := range c.LLM.Providers {
		if !slices.Contains([]enum.LLMProtocol{enum.ProtocolOpenAI, enum.ProtocolAnthropic}, p.Protocol) || p.BaseURL == "" || p.Model == "" {
			errs = append(errs, fmt.Errorf("llm.providers.%s needs protocol openai|anthropic, base_url, model", name))
		}
	}
	if c.GitHub.Auth != enum.AuthGH {
		errs = append(errs, fmt.Errorf("github.auth %q not implemented", c.GitHub.Auth))
	}
	if c.Workflow.AdmissionLabel == "" || !slices.Contains([]enum.DuplicatePolicy{enum.DuplicateHint, enum.DuplicateSkip}, c.Workflow.DuplicatePolicy) {
		errs = append(errs, errors.New("workflow.admission_label required, duplicate_policy must be hint|skip"))
	}
	f := c.Feishu
	if f.AppID == "" || f.AppSecret == "" || f.ChatID == "" || f.OwnerOpenID == "" {
		errs = append(errs, errors.New("feishu.app_id, app_secret, chat_id, owner_open_id are required"))
	}
	return errors.Join(errs...)
}

func (c *Config) validateAgents() error {
	var errs []error
	for name, p := range c.Agents.Providers {
		if p.Type != enum.AgentCodex && p.Type != enum.AgentClaude {
			errs = append(errs, fmt.Errorf("agents.providers.%s.type %q must be codex|claude", name, p.Type))
		}
	}
	for _, role := range []string{c.Agents.Roles.Development, c.Agents.Roles.Review, c.Agents.Roles.Fix} {
		if _, ok := c.Agents.Providers[role]; !ok {
			errs = append(errs, fmt.Errorf("agents.roles: %q is not a provider", role))
		}
	}
	if c.Agents.MaxConcurrent < 1 {
		errs = append(errs, errors.New("agents.max_concurrent must be >= 1"))
	}
	return errors.Join(errs...)
}

func (c *Config) validateRepos() error {
	var errs []error
	seen := map[string]bool{}
	for _, r := range c.Repositories {
		if !repoPattern.MatchString(r.GitHub) || seen[r.GitHub] {
			errs = append(errs, fmt.Errorf("repository %q must be unique owner/name", r.GitHub))
		}
		if seen[r.WorktreePath] {
			errs = append(errs, fmt.Errorf("repository %s: worktree_path is shared", r.GitHub))
		}
		seen[r.GitHub], seen[r.WorktreePath] = true, true
		if _, err := os.Stat(filepath.Join(r.LocalPath, ".git")); err != nil {
			errs = append(errs, fmt.Errorf("repository %s: local_path is not a git repository", r.GitHub))
		}
		if r.BaseBranch == "" || !slices.Contains([]enum.CleanPolicy{enum.CleanNone, enum.CleanImmediate, enum.CleanRetain}, r.Clean) || r.RetainDays < 1 {
			errs = append(errs, fmt.Errorf("repository %s: base_branch required, clean none|immediate|retain, retain_days > 0", r.GitHub))
		}
	}
	return errors.Join(errs...)
}

// DataDir holds the lock file and agent logs next to the database.
func (c *Config) DataDir() string { return filepath.Dir(c.DB.DSN) }

// Repo finds a configured repository by owner/name.
func (c *Config) Repo(name string) (Repo, bool) {
	i := slices.IndexFunc(c.Repositories, func(r Repo) bool { return r.GitHub == name })
	if i < 0 {
		return Repo{}, false
	}
	return c.Repositories[i], true
}

// Secrets lists plaintext secrets that must never leave the machine in a diff.
func (c *Config) Secrets() []string {
	out := []string{c.Feishu.AppSecret}
	for _, p := range c.LLM.Providers {
		if p.APIKey != "" {
			out = append(out, p.APIKey)
		}
	}
	return out
}

// absPath expands ~ and resolves p against the working directory; "" stays "" so defaults still apply.
// Paths must be absolute: git -C and agents run in other directories.
func absPath(p string) string {
	if p == "" {
		return p
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}
