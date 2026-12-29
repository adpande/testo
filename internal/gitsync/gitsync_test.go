package gitsync

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"testo/internal/config"
)

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestSyncCloneAndPull(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	root := t.TempDir()
	srcDir := filepath.Join(root, "remote")
	if err := os.MkdirAll(filepath.Join(srcDir, "e2e", "1_auth"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "e2e", "1_auth", "1_login.md"), []byte("Login."), 0o644); err != nil {
		t.Fatal(err)
	}

	mustGit(t, srcDir, "init", "-b", "main")
	mustGit(t, srcDir, "config", "user.email", "test@example.com")
	mustGit(t, srcDir, "config", "user.name", "Test User")
	mustGit(t, srcDir, "add", ".")
	mustGit(t, srcDir, "commit", "-m", "initial")

	destTestCases := filepath.Join(root, "workspace", "testcases")
	cfg := config.GitConfig{
		RepoURL: "file://" + srcDir,
		Branch:  "main",
		Subdir:  "e2e",
		Depth:   0,
	}

	resolved, err := Sync(context.Background(), cfg, destTestCases)
	if err != nil {
		t.Fatalf("initial sync failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(resolved, "1_auth", "1_login.md")); err != nil {
		t.Fatalf("expected cloned testcase: %v", err)
	}

	// Add a new commit and re-sync.
	if err := os.WriteFile(filepath.Join(srcDir, "e2e", "1_auth", "2_logout.md"), []byte("Logout."), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, srcDir, "add", ".")
	mustGit(t, srcDir, "commit", "-m", "add logout")

	resolved2, err := Sync(context.Background(), cfg, destTestCases)
	if err != nil {
		t.Fatalf("second sync failed: %v", err)
	}
	if resolved2 != resolved {
		t.Fatalf("expected same resolved dir, got %q vs %q", resolved2, resolved)
	}
	if _, err := os.Stat(filepath.Join(resolved, "1_auth", "2_logout.md")); err != nil {
		t.Fatalf("expected pulled testcase: %v", err)
	}
}

func TestSyncRefusesNonEmptyNonGitDir(t *testing.T) {
	root := t.TempDir()
	tcDir := filepath.Join(root, "testcases")
	if err := os.MkdirAll(tcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tcDir, "local.md"), []byte("Local."), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.GitConfig{RepoURL: "https://example.com/repo.git"}
	if _, err := Sync(context.Background(), cfg, tcDir); err == nil {
		t.Fatalf("expected error refusing to overwrite non-empty non-git dir")
	}
}
