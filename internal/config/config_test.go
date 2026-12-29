package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsWhenMissingAndNotExplicit(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.yaml"), false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Ollama.URL != "http://localhost:11434" {
		t.Fatalf("unexpected default URL: %s", cfg.Ollama.URL)
	}
	if cfg.TestCasesDir != "testcases" {
		t.Fatalf("unexpected default testcases_dir: %s", cfg.TestCasesDir)
	}
	if cfg.Browser.Engine != EngineLightpanda {
		t.Fatalf("unexpected default engine: %s", cfg.Browser.Engine)
	}
	if !cfg.Browser.IsLayoutless() {
		t.Fatalf("expected lightpanda to be layoutless by default")
	}
}

func TestLoadFromYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "testo.yaml")
	content := `
ollama:
  model: "qwen2.5"
browser:
  engine: "lightpanda"
  headless: false
runner:
  max_steps: 8
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Ollama.Model != "qwen2.5" {
		t.Fatalf("expected model qwen2.5, got %s", cfg.Ollama.Model)
	}
	if cfg.Ollama.URL != "http://localhost:11434" {
		t.Fatalf("expected default URL preserved, got %s", cfg.Ollama.URL)
	}
	if cfg.Browser.Engine != EngineLightpanda {
		t.Fatalf("expected engine lightpanda, got %s", cfg.Browser.Engine)
	}
	if !cfg.Browser.IsLayoutless() {
		t.Fatalf("expected lightpanda to default to layoutless=true")
	}
	if cfg.Browser.Headless {
		t.Fatalf("expected headless=false")
	}
	if cfg.Runner.MaxSteps != 8 {
		t.Fatalf("expected max_steps=8, got %d", cfg.Runner.MaxSteps)
	}
}

func TestBrowserValidateAndExplicitLayoutless(t *testing.T) {
	f := false
	b := BrowserConfig{Engine: "lightpanda", Layoutless: &f}
	if b.IsLayoutless() {
		t.Fatalf("expected explicit layoutless=false to override default")
	}
	if err := b.Validate(); err != nil {
		t.Fatalf("unexpected validate error: %v", err)
	}

	if err := (BrowserConfig{Engine: "cdp"}).Validate(); err == nil {
		t.Fatalf("expected error when cdp_url is missing for cdp engine")
	}
	if err := (BrowserConfig{Engine: "cdp", CDPURL: "ws://127.0.0.1:9222"}).Validate(); err != nil {
		t.Fatalf("unexpected validate error for cdp with URL: %v", err)
	}
	if err := (BrowserConfig{Engine: "unknown-browser"}).Validate(); err == nil {
		t.Fatalf("expected error for unsupported engine")
	}
	if got := (BrowserConfig{Engine: "headless-shell"}).NormalizedEngine(); got != EngineChromeHeadlessShell {
		t.Fatalf("expected alias normalization to %s, got %s", EngineChromeHeadlessShell, got)
	}
}

func TestReportDefaultsAndHistoryOverride(t *testing.T) {
	cfg := Default()
	if cfg.Report.Dir != "reports" {
		t.Fatalf("expected default report.dir=reports, got %q", cfg.Report.Dir)
	}
	if !cfg.Report.HistoryEnabled() {
		t.Fatalf("expected report history enabled by default")
	}
	if len(cfg.Report.Formats) != 2 {
		t.Fatalf("expected 2 default report formats, got %v", cfg.Report.Formats)
	}

	path := filepath.Join(t.TempDir(), "testo.yaml")
	content := `
report:
  dir: ""
  history: false
  formats:
    - "html"
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if loaded.Report.Dir != "reports" {
		t.Fatalf("expected empty report.dir to fall back to default reports so every run is saved, got %q", loaded.Report.Dir)
	}
	if loaded.Report.HistoryEnabled() {
		t.Fatalf("expected explicit history=false")
	}
	if len(loaded.Report.Formats) != 1 || loaded.Report.Formats[0] != "html" {
		t.Fatalf("unexpected report formats: %v", loaded.Report.Formats)
	}
}

func TestGoogleChatConfig(t *testing.T) {
	cfg := Default()
	if cfg.Notifications.GoogleChat.IsEnabled() {
		t.Fatalf("expected Google Chat disabled when webhook_url is empty")
	}

	g := GoogleChatConfig{WebhookURL: "https://chat.googleapis.com/v1/spaces/ABC/messages?key=1&token=2"}
	if !g.IsEnabled() {
		t.Fatalf("expected Google Chat auto-enabled when webhook_url is set")
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("unexpected validate error: %v", err)
	}

	disabled := false
	g.Enabled = &disabled
	if g.IsEnabled() {
		t.Fatalf("expected explicit enabled=false to disable notifications")
	}

	bad := GoogleChatConfig{WebhookURL: "ftp://invalid", Mode: "summary"}
	if err := bad.Validate(); err == nil {
		t.Fatalf("expected error for non-http webhook URL")
	}
	badMode := GoogleChatConfig{Mode: "invalid"}
	if err := badMode.Validate(); err == nil {
		t.Fatalf("expected error for invalid mode")
	}
	if got := (GoogleChatConfig{}).NormalizedOn(); got != "failure" {
		t.Fatalf("expected default on=failure, got %q", got)
	}
	if got := (GoogleChatConfig{On: "always"}).NormalizedOn(); got != "all" {
		t.Fatalf("expected alias always->all, got %q", got)
	}
	if err := (GoogleChatConfig{On: "sometimes"}).Validate(); err == nil {
		t.Fatalf("expected error for invalid on value")
	}
}

func TestRunnerSharedGroupSessionConfig(t *testing.T) {
	cfg := Default()
	if !cfg.Runner.ShareGroupSession() {
		t.Fatalf("expected shared_group_session to default to true")
	}
	f := false
	cfg.Runner.SharedGroupSession = &f
	if cfg.Runner.ShareGroupSession() {
		t.Fatalf("expected explicit shared_group_session=false")
	}
	if cfg.Runner.Concurrency != 1 {
		t.Fatalf("expected default concurrency=1, got %d", cfg.Runner.Concurrency)
	}
}

func TestEnvFileAndPlaceholderExpansion(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env.test")
	envContent := `
# Comment line
export TESTO_TEST_URL="https://envfile.example.com"
TESTO_TEST_MODEL='qwen2.5'
`
	if err := os.WriteFile(envPath, []byte(envContent), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TESTO_TEST_URL", "")
	_ = os.Unsetenv("TESTO_TEST_URL")
	_ = os.Unsetenv("TESTO_TEST_MODEL")
	t.Cleanup(func() {
		_ = os.Unsetenv("TESTO_TEST_URL")
		_ = os.Unsetenv("TESTO_TEST_MODEL")
	})

	if err := LoadEnvFile(envPath, true); err != nil {
		t.Fatalf("LoadEnvFile failed: %v", err)
	}

	yamlBytes := []byte(`
url: "${TESTO_TEST_URL}"
model: "${TESTO_TEST_MODEL}"
fallback: "${TESTO_UNSET_VAR:-default-val}"
`)
	expanded := string(ExpandEnvPlaceholders(yamlBytes))
	if !containsAll(expanded, "https://envfile.example.com", "qwen2.5", "default-val") {
		t.Fatalf("unexpected expanded YAML:\n%s", expanded)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestGitConfigValidationAndDefaults(t *testing.T) {
	cfg := Default()
	if cfg.Git.IsEnabled() || cfg.Git.ShouldAutoSync() {
		t.Fatalf("expected git sync disabled when repo_url is empty")
	}

	g := GitConfig{RepoURL: "https://github.com/org/testcases.git", Branch: "main", Subdir: "e2e", Depth: 1}
	if !g.IsEnabled() || !g.ShouldAutoSync() {
		t.Fatalf("expected git auto_sync enabled by default when repo_url is set")
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("unexpected validate error: %v", err)
	}

	f := false
	g.AutoSync = &f
	if g.ShouldAutoSync() {
		t.Fatalf("expected explicit auto_sync=false")
	}

	if err := (GitConfig{RepoURL: "--upload-pack=evil"}).Validate(); err == nil {
		t.Fatalf("expected error for repo_url starting with '-'")
	}
	if err := (GitConfig{RepoURL: "https://example.com/r.git", Subdir: "../escape"}).Validate(); err == nil {
		t.Fatalf("expected error for path traversal in subdir")
	}
}
