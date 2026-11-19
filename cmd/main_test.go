package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dev_orchestrator/internal/config"
)

func TestLockRejectsSecondInstance(t *testing.T) {
	dir := t.TempDir()
	unlock, err := lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock(dir); err == nil {
		t.Fatal("second lock must fail")
	}
	unlock()
	again, err := lock(dir)
	if err != nil {
		t.Fatalf("lock after unlock: %v", err)
	}
	again()
}

func TestCheckToolsRequiresGitAndGhForGhAuth(t *testing.T) {
	cfg := &config.Config{GitHub: config.GitHub{Auth: "gh"}}
	t.Setenv("PATH", t.TempDir()) // nothing installed
	err := checkTools(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "git ") || !strings.Contains(err.Error(), "gh ") {
		t.Fatalf("err = %v, want both git and gh missing", err)
	}
	bin := t.TempDir()
	for _, name := range []string{"git", "gh"} {
		os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho v1\n"), 0o755)
	}
	t.Setenv("PATH", bin)
	if err := checkTools(context.Background(), cfg); err != nil {
		t.Fatalf("installed tools rejected: %v", err)
	}
}
