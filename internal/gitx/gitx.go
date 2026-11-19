// Package gitx wraps the git CLI for task worktrees.
package gitx

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"
)

// disabledPushURL makes any push from the task worktree fail, so only Push can publish.
const disabledPushURL = "DISABLED-BY-ORCHESTRATOR"

func run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// EnsureWorktree creates the task worktree from origin/base, or reuses it if present.
func EnsureWorktree(ctx context.Context, local, wt, branch, base string) error {
	if _, err := run(ctx, wt, "rev-parse", "--is-inside-work-tree"); err != nil {
		if _, err := run(ctx, local, "fetch", "-q", "origin", base); err != nil {
			return err
		}
		if _, err := run(ctx, local, "worktree", "add", "-q", "-B", branch, wt, "origin/"+base); err != nil {
			return err
		}
	}
	if _, err := run(ctx, local, "config", "extensions.worktreeConfig", "true"); err != nil {
		return err
	}
	_, err := run(ctx, wt, "config", "--worktree", "remote.origin.pushurl", disabledPushURL)
	return err
}

// ChangedFiles lists committed and uncommitted changes against origin/base.
func ChangedFiles(ctx context.Context, wt, base string) ([]string, error) {
	committed, err := run(ctx, wt, "diff", "--name-only", "origin/"+base+"...HEAD")
	if err != nil {
		return nil, err
	}
	status, err := run(ctx, wt, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var files []string
	add := func(f string) {
		if f != "" && !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
	}
	for f := range strings.SplitSeq(committed, "\n") {
		add(f)
	}
	for line := range strings.SplitSeq(status, "\n") {
		if len(line) <= 3 {
			continue
		}
		file := line[3:]
		if _, to, renamed := strings.Cut(file, " -> "); renamed {
			file = to
		}
		add(file)
	}
	return files, nil
}

// Diff returns the committed diff against origin/base.
func Diff(ctx context.Context, wt, base string) (string, error) {
	return run(ctx, wt, "diff", "origin/"+base+"...HEAD")
}

// CommitAll commits every change; nothing to commit is not an error.
func CommitAll(ctx context.Context, wt, msg string) error {
	status, err := run(ctx, wt, "status", "--porcelain")
	if err != nil || status == "" {
		return err
	}
	if _, err := run(ctx, wt, "add", "-A"); err != nil {
		return err
	}
	_, err = run(ctx, wt, "commit", "-q", "-m", msg)
	return err
}

// Head returns the worktree HEAD SHA.
func Head(ctx context.Context, wt string) (string, error) {
	return run(ctx, wt, "rev-parse", "HEAD")
}

func originURL(ctx context.Context, local string) (string, error) {
	return run(ctx, local, "remote", "get-url", "origin")
}

// RemoteSHA returns the remote branch SHA, or "" if the branch does not exist.
func RemoteSHA(ctx context.Context, local, branch string) (string, error) {
	url, err := originURL(ctx, local)
	if err != nil {
		return "", err
	}
	out, err := run(ctx, local, "ls-remote", url, "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	sha, _, _ := strings.Cut(out, "\t")
	return sha, nil
}

// Push publishes HEAD to the branch; lease is the SHA the remote must still have ("" = absent).
func Push(ctx context.Context, local, wt, branch, lease string) error {
	url, err := originURL(ctx, local)
	if err != nil {
		return err
	}
	ref := "refs/heads/" + branch
	_, err = run(ctx, wt, "push", "-q", url, "HEAD:"+ref, "--force-with-lease="+ref+":"+lease)
	return err
}

// Contains fetches branch and reports whether sha is already in HEAD, so a push cannot drop others' commits.
func Contains(ctx context.Context, wt, branch, sha string) (bool, error) {
	if _, err := run(ctx, wt, "fetch", "-q", "origin", "refs/heads/"+branch); err != nil {
		return false, err
	}
	_, err := run(ctx, wt, "merge-base", "--is-ancestor", sha, "HEAD")
	return err == nil, nil
}

// RemoveWorktree deletes the worktree and its local branch; missing ones are ignored.
func RemoveWorktree(ctx context.Context, local, wt, branch string) error {
	if _, err := os.Stat(wt); err == nil {
		if _, err := run(ctx, local, "worktree", "remove", "--force", wt); err != nil {
			return err
		}
	}
	if _, err := run(ctx, local, "rev-parse", "--verify", "-q", "refs/heads/"+branch); err != nil {
		return nil
	}
	_, err := run(ctx, local, "branch", "-D", branch)
	return err
}

// Protected reports whether file matches a protected pattern; "dir/**" matches by prefix.
func Protected(file string, patterns []string) bool {
	for _, p := range patterns {
		if prefix, ok := strings.CutSuffix(p, "**"); ok && strings.HasPrefix(file, prefix) {
			return true
		}
		if ok, _ := path.Match(p, file); ok {
			return true
		}
	}
	return false
}

const testOutputTail = 8 << 10

// RunTest runs the repository test command; env nil inherits the process env.
func RunTest(ctx context.Context, dir, command string, env []string) (bool, string) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	if len(out) > testOutputTail {
		out = out[len(out)-testOutputTail:]
	}
	return err == nil, string(out)
}
