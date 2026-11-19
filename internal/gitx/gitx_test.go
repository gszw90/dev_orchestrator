package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo returns a local clone whose origin is a bare repo with one commit on main.
func newRepo(t *testing.T) (local, remote string) {
	t.Helper()
	dir := t.TempDir()
	remote, local = filepath.Join(dir, "remote.git"), filepath.Join(dir, "local")
	git(t, dir, "init", "-q", "--bare", "-b", "main", remote)
	git(t, dir, "clone", "-q", remote, local)
	git(t, local, "config", "user.email", "t@t")
	git(t, local, "config", "user.name", "t")
	os.WriteFile(filepath.Join(local, "a.txt"), []byte("a\n"), 0o644)
	git(t, local, "add", ".")
	git(t, local, "commit", "-qm", "init")
	git(t, local, "push", "-q", "origin", "main")
	return local, remote
}

func TestWorktreePublishFlow(t *testing.T) {
	ctx := context.Background()
	local, remote := newRepo(t)
	wt := filepath.Join(t.TempDir(), "wt", "issue-7")

	for range 2 { // second call must reuse the worktree
		if err := EnsureWorktree(ctx, local, wt, "ai/issue-7", "main"); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(wt, "b.txt"), []byte("b\n"), 0o644)
	files, err := ChangedFiles(ctx, wt, "main")
	if err != nil || strings.Join(files, ",") != "b.txt" {
		t.Fatalf("changed = %v, %v", files, err)
	}
	if out, err := exec.Command("git", "-C", wt, "push", "origin", "HEAD:refs/heads/x").CombinedOutput(); err == nil {
		t.Fatalf("plain push from worktree must fail:\n%s", out)
	}

	if err := CommitAll(ctx, wt, "feat: b"); err != nil {
		t.Fatal(err)
	}
	head, _ := Head(ctx, wt)
	if got, _ := RemoteSHA(ctx, local, "ai/issue-7"); got != "" {
		t.Fatalf("remote sha before push = %q", got)
	}
	if err := Push(ctx, local, wt, "ai/issue-7", ""); err != nil {
		t.Fatal(err)
	}
	if got := git(t, remote, "rev-parse", "ai/issue-7"); got != head {
		t.Fatalf("remote = %s, want %s", got, head)
	}
	other := filepath.Join(t.TempDir(), "other")
	git(t, local, "worktree", "add", "-q", "--detach", other, "origin/main")
	git(t, other, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "foreign")
	git(t, other, "push", "-q", remote, "HEAD:refs/heads/foreign")
	foreign := git(t, other, "rev-parse", "HEAD")
	if ok, err := Contains(ctx, wt, "ai/issue-7", head); !ok || err != nil {
		t.Fatalf("own pushed head must be contained: %v %v", ok, err)
	}
	if ok, _ := Contains(ctx, wt, "foreign", foreign); ok {
		t.Fatal("foreign commit reported as contained")
	}
	os.WriteFile(filepath.Join(wt, "c.txt"), []byte("c\n"), 0o644)
	if err := CommitAll(ctx, wt, "feat: c"); err != nil {
		t.Fatal(err)
	}
	if err := Push(ctx, local, wt, "ai/issue-7", strings.Repeat("0", 40)); err == nil {
		t.Fatal("push with stale lease must fail")
	}

	if err := RemoveWorktree(ctx, local, wt, "ai/issue-7"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatal("worktree still exists")
	}
	if err := RemoveWorktree(ctx, local, wt, "ai/issue-7"); err != nil {
		t.Fatalf("second remove must be a no-op: %v", err)
	}
}

func TestProtected(t *testing.T) {
	patterns := []string{".github/workflows/**", "go.sum", "*.lock"}
	for file, want := range map[string]bool{
		".github/workflows/ci.yml": true,
		"go.sum":                   true,
		"yarn.lock":                true,
		"pkg/go.sum":               false,
		"main.go":                  false,
	} {
		if got := Protected(file, patterns); got != want {
			t.Errorf("Protected(%q) = %v", file, got)
		}
	}
}

func TestRunTest(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if ok, out := RunTest(ctx, dir, "echo hi", nil); !ok || !strings.Contains(out, "hi") {
		t.Fatalf("ok=%v out=%q", ok, out)
	}
	if ok, _ := RunTest(ctx, dir, "exit 3", nil); ok {
		t.Fatal("failing command reported ok")
	}
}
