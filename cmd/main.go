// Command dev_orchestrator runs the personal issue-to-merge pipeline.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/feishu"
	"dev_orchestrator/internal/github"
	"dev_orchestrator/internal/llm"
	"dev_orchestrator/internal/store"
	"dev_orchestrator/internal/workflow"
)

func main() {
	path := flag.String("config", config.DefaultPath, "config file")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path); err != nil {
		fmt.Fprintln(os.Stderr, "dev_orchestrator:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, path string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	unlock, err := lock(cfg.DataDir())
	if err != nil {
		return err
	}
	defer unlock()
	db, err := store.Open(ctx, cfg.DB.DSN)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := checkAgents(ctx, cfg); err != nil {
		return err
	}
	token, err := github.TokenFromGH(ctx)
	if err != nil {
		return err
	}
	gh, err := github.New(token, "")
	if err != nil {
		return err
	}
	fs := feishu.New(cfg.Feishu)
	engine := workflow.New(cfg, db, gh, fs, llm.New(cfg.LLM))

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	listenErr := make(chan error, 1)
	go func() { listenErr <- fs.Listen(ctx, engine.HandleAction) }()
	stopped := make(chan struct{})
	go func() { engine.Run(ctx); close(stopped) }()
	slog.Info("started", "repositories", len(cfg.Repositories))
	select {
	case <-ctx.Done():
	case err = <-listenErr:
		err = fmt.Errorf("feishu long connection: %w", err)
		cancel()
	}
	<-stopped // let running steps record their outcome before the DB closes
	return err
}

// lock keeps a second instance from processing the same tasks.
func lock(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("已有实例在运行")
		}
		return nil, fmt.Errorf("lock data dir: %w", err)
	}
	return func() { f.Close() }, nil
}

// checkAgents fails fast when an agent CLI is missing from PATH.
func checkAgents(ctx context.Context, cfg *config.Config) error {
	for name, p := range cfg.Agents.Providers {
		if out, err := exec.CommandContext(ctx, p.Command, "--version").CombinedOutput(); err != nil {
			return fmt.Errorf("agent %s (%s --version): %w: %s", name, p.Command, err, out)
		}
	}
	return nil
}
