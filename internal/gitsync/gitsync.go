package gitsync

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"testo/internal/config"
)

// CloneDir returns the local directory where the configured Git repo is cloned.
// When git.subdir is empty, it clones directly into testCasesDir.
// When git.subdir is set, it clones into a sibling ".testo-git-repo" directory.
func CloneDir(cfg config.GitConfig, testCasesDir string) string {
	if strings.TrimSpace(cfg.Subdir) == "" {
		return testCasesDir
	}
	return filepath.Join(filepath.Dir(testCasesDir), ".testo-git-repo")
}

// ResolvedTestCasesDir returns the directory path containing test cases after sync.
func ResolvedTestCasesDir(cfg config.GitConfig, testCasesDir string) string {
	sub := strings.TrimSpace(cfg.Subdir)
	if !cfg.IsEnabled() || sub == "" {
		return testCasesDir
	}
	return filepath.Join(CloneDir(cfg, testCasesDir), filepath.FromSlash(sub))
}

// Sync clones the configured Git repository if missing, or fetches/pulls updates
// if already cloned. Returns the resolved test cases directory path.
func Sync(ctx context.Context, cfg config.GitConfig, testCasesDir string) (string, error) {
	if !cfg.IsEnabled() {
		return testCasesDir, nil
	}
	if err := cfg.Validate(); err != nil {
		return "", err
	}

	repoURL := strings.TrimSpace(cfg.RepoURL)
	branch := strings.TrimSpace(cfg.Branch)
	cloneDir := CloneDir(cfg, testCasesDir)

	if _, err := os.Stat(filepath.Join(cloneDir, ".git")); err == nil {
		// Repository already cloned: fetch, optionally checkout branch, and fast-forward pull.
		fetchArgs := []string{"-C", cloneDir, "fetch", "origin"}
		if branch != "" {
			fetchArgs = append(fetchArgs, branch)
		}
		if err := runGit(ctx, fetchArgs...); err != nil {
			return "", fmt.Errorf("git fetch in %q: %w", cloneDir, err)
		}

		if branch != "" {
			if err := runGit(ctx, "-C", cloneDir, "checkout", branch); err != nil {
				return "", fmt.Errorf("git checkout %q in %q: %w", branch, cloneDir, err)
			}
		}

		pullArgs := []string{"-C", cloneDir, "pull", "--ff-only"}
		if branch != "" {
			pullArgs = append(pullArgs, "origin", branch)
		}
		if err := runGit(ctx, pullArgs...); err != nil {
			return "", fmt.Errorf("git pull in %q: %w", cloneDir, err)
		}
	} else {
		if entries, readErr := os.ReadDir(cloneDir); readErr == nil && len(entries) > 0 {
			return "", fmt.Errorf("directory %q already exists and is not a git repository; move/empty it or set git.subdir in testo.yaml", cloneDir)
		}
		if err := os.MkdirAll(filepath.Dir(cloneDir), 0o755); err != nil {
			return "", fmt.Errorf("create parent dir for %q: %w", cloneDir, err)
		}

		cloneArgs := []string{"clone"}
		if branch != "" {
			cloneArgs = append(cloneArgs, "--branch", branch)
		}
		if cfg.Depth > 0 {
			cloneArgs = append(cloneArgs, "--depth", fmt.Sprintf("%d", cfg.Depth))
		}
		cloneArgs = append(cloneArgs, "--", repoURL, cloneDir)

		if err := runGit(ctx, cloneArgs...); err != nil {
			return "", fmt.Errorf("git clone %q into %q: %w", repoURL, cloneDir, err)
		}
	}

	resolved := ResolvedTestCasesDir(cfg, testCasesDir)
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("synced testcases directory %q not found: %w", resolved, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("synced testcases path %q is not a directory", resolved)
	}
	return resolved, nil
}

func runGit(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}
