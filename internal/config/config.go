package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

const DefaultFile = "testo.yaml"

const (
	EngineChromium            = "chromium"
	EngineChromeHeadlessShell = "chrome-headless-shell"
	EngineLightpanda          = "lightpanda"
	EngineObscura             = "obscura"
	EngineMoli                = "moli"
	EngineCDP                 = "cdp"
)

// SupportedEngines returns the canonical list of supported browser.engine values.
func SupportedEngines() []string {
	return []string{
		EngineChromium,
		EngineChromeHeadlessShell,
		EngineLightpanda,
		EngineObscura,
		EngineMoli,
		EngineCDP,
	}
}

type Config struct {
	EnvFile       string              `yaml:"env_file"`
	Ollama        OllamaConfig        `yaml:"ollama"`
	TestCasesDir  string              `yaml:"testcases_dir"`
	Git           GitConfig           `yaml:"git"`
	Browser       BrowserConfig       `yaml:"browser"`
	Runner        RunnerConfig        `yaml:"runner"`
	Report        ReportConfig        `yaml:"report"`
	Server        ServerConfig        `yaml:"server"`
	Notifications NotificationsConfig `yaml:"notifications"`
	Visual        VisualConfig        `yaml:"visual"`
}

type VisualConfig struct {
	Enabled         bool    `yaml:"enabled"`
	BaselineDir     string  `yaml:"baseline_dir"`
	DiffDir         string  `yaml:"diff_dir"`
	Threshold       float64 `yaml:"threshold"`
	UpdateBaselines bool    `yaml:"update_baselines"`
}

type GitConfig struct {
	RepoURL  string `yaml:"repo_url"`
	Branch   string `yaml:"branch"`
	Subdir   string `yaml:"subdir"`
	AutoSync *bool  `yaml:"auto_sync"`
	Depth    int    `yaml:"depth"`
}

// IsEnabled reports whether a remote Git test case repository is configured.
func (g GitConfig) IsEnabled() bool {
	return strings.TrimSpace(g.RepoURL) != ""
}

// ShouldAutoSync reports whether Testo should clone/pull automatically before running/listing.
// Defaults to true whenever repo_url is set unless auto_sync is explicitly false.
func (g GitConfig) ShouldAutoSync() bool {
	if !g.IsEnabled() {
		return false
	}
	if g.AutoSync != nil {
		return *g.AutoSync
	}
	return true
}

// Validate checks Git repository settings when repo_url is configured.
func (g GitConfig) Validate() error {
	if !g.IsEnabled() {
		return nil
	}
	repo := strings.TrimSpace(g.RepoURL)
	if strings.HasPrefix(repo, "-") {
		return fmt.Errorf("git.repo_url must not start with '-'")
	}
	branch := strings.TrimSpace(g.Branch)
	if strings.HasPrefix(branch, "-") {
		return fmt.Errorf("git.branch must not start with '-'")
	}
	sub := strings.TrimSpace(g.Subdir)
	if sub != "" {
		if strings.HasPrefix(sub, "/") || strings.Contains(sub, "..") {
			return fmt.Errorf("git.subdir %q must be a relative path without '..'", g.Subdir)
		}
	}
	if g.Depth < 0 {
		return fmt.Errorf("git.depth must be >= 0")
	}
	return nil
}

type NotificationsConfig struct {
	GoogleChat GoogleChatConfig `yaml:"google_chat"`
}

type GoogleChatConfig struct {
	Enabled        *bool  `yaml:"enabled"`
	WebhookURL     string `yaml:"webhook_url"`
	Mode           string `yaml:"mode"`
	On             string `yaml:"on"`
	TimeoutSeconds int    `yaml:"timeout_seconds"`
}

// NormalizedOn returns "failure" (default) or "all".
func (g GoogleChatConfig) NormalizedOn() string {
	switch strings.ToLower(strings.TrimSpace(g.On)) {
	case "", "failure", "failures", "fail", "on_failure":
		return "failure"
	case "all", "always", "both":
		return "all"
	default:
		return strings.ToLower(strings.TrimSpace(g.On))
	}
}

// IsEnabled reports whether Google Chat failure notifications should be sent.
// Defaults to true whenever webhook_url is non-empty unless enabled is explicitly false.
func (g GoogleChatConfig) IsEnabled() bool {
	if g.Enabled != nil {
		return *g.Enabled && strings.TrimSpace(g.WebhookURL) != ""
	}
	return strings.TrimSpace(g.WebhookURL) != ""
}

// NormalizedMode returns "per_test" (default) or "summary".
func (g GoogleChatConfig) NormalizedMode() string {
	switch strings.ToLower(strings.TrimSpace(g.Mode)) {
	case "", "per_test", "per-test", "immediate":
		return "per_test"
	case "summary", "digest", "batch":
		return "summary"
	default:
		return strings.ToLower(strings.TrimSpace(g.Mode))
	}
}

// Validate checks Google Chat webhook configuration when enabled.
func (g GoogleChatConfig) Validate() error {
	mode := g.NormalizedMode()
	if mode != "per_test" && mode != "summary" {
		return fmt.Errorf("unsupported notifications.google_chat.mode %q (supported: per_test, summary)", g.Mode)
	}
	on := g.NormalizedOn()
	if on != "failure" && on != "all" {
		return fmt.Errorf("unsupported notifications.google_chat.on %q (supported: failure, all)", g.On)
	}
	if !g.IsEnabled() {
		return nil
	}
	u := strings.TrimSpace(g.WebhookURL)
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return fmt.Errorf("notifications.google_chat.webhook_url must start with http:// or https://")
	}
	return nil
}

type ServerConfig struct {
	Addr string     `yaml:"addr"`
	Auth AuthConfig `yaml:"auth"`
}

type AuthConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// Validate checks server auth configuration when enabled.
func (s ServerConfig) Validate() error {
	if s.Auth.Enabled {
		if strings.TrimSpace(s.Auth.Username) == "" || s.Auth.Password == "" {
			return fmt.Errorf("server.auth.username and server.auth.password are required when server.auth.enabled is true")
		}
	}
	return nil
}

type ReportConfig struct {
	Dir     string   `yaml:"dir"`
	History *bool    `yaml:"history"`
	Formats []string `yaml:"formats"`
}

// HistoryEnabled reports whether run history is persisted for trend graphs.
func (r ReportConfig) HistoryEnabled() bool {
	if r.History != nil {
		return *r.History
	}
	return true
}

type OllamaConfig struct {
	URL            string  `yaml:"url"`
	Model          string  `yaml:"model"`
	TimeoutSeconds int     `yaml:"timeout_seconds"`
	Temperature    float64 `yaml:"temperature"`
}

type BrowserConfig struct {
	Engine             string   `yaml:"engine"`
	Headless           bool     `yaml:"headless"`
	CDPURL             string   `yaml:"cdp_url"`
	ExecutablePath     string   `yaml:"executable_path"`
	Args               []string `yaml:"args"`
	Layoutless         *bool    `yaml:"layoutless"`
	ViewportWidth      int      `yaml:"viewport_width"`
	ViewportHeight     int      `yaml:"viewport_height"`
	StepTimeoutSeconds int      `yaml:"step_timeout_seconds"`
	ScreenshotDir      string   `yaml:"screenshot_dir"`
}

// NormalizedEngine returns the canonical lowercase browser engine name.
func (b BrowserConfig) NormalizedEngine() string {
	switch strings.ToLower(strings.TrimSpace(b.Engine)) {
	case "":
		return EngineLightpanda
	case "chrome", "chromium":
		return EngineChromium
	case "chrome-headless-shell", "headless-shell", "headless_shell":
		return EngineChromeHeadlessShell
	case "lightpanda":
		return EngineLightpanda
	case "obscura":
		return EngineObscura
	case "moli":
		return EngineMoli
	case "cdp", "remote":
		return EngineCDP
	default:
		return strings.ToLower(strings.TrimSpace(b.Engine))
	}
}

// IsLayoutless reports whether the browser skips pixel layout and rendering.
// If browser.layoutless is omitted, layoutless mode defaults to true for
// lightpanda, obscura, and moli.
func (b BrowserConfig) IsLayoutless() bool {
	if b.Layoutless != nil {
		return *b.Layoutless
	}
	switch b.NormalizedEngine() {
	case EngineLightpanda, EngineObscura, EngineMoli:
		return true
	default:
		return false
	}
}

// Validate checks browser configuration for unsupported engines or missing required fields.
func (b BrowserConfig) Validate() error {
	engine := b.NormalizedEngine()
	switch engine {
	case EngineChromium, EngineChromeHeadlessShell, EngineLightpanda, EngineObscura, EngineMoli:
		return nil
	case EngineCDP:
		if strings.TrimSpace(b.CDPURL) == "" {
			return fmt.Errorf("browser.cdp_url is required when browser.engine is %q", EngineCDP)
		}
		return nil
	default:
		return fmt.Errorf("unsupported browser.engine %q (supported: %s)", b.Engine, strings.Join(SupportedEngines(), ", "))
	}
}

type RunnerConfig struct {
	BaseURL            string `yaml:"base_url"`
	MaxSteps           int    `yaml:"max_steps"`
	WaitAfterActionMs  int    `yaml:"wait_after_action_ms"`
	SharedGroupSession *bool  `yaml:"shared_group_session"`
	Concurrency        int    `yaml:"concurrency"`
}

// ShareGroupSession reports whether tests inside the same group share a browser session.
// Defaults to true unless explicitly set to false.
func (r RunnerConfig) ShareGroupSession() bool {
	if r.SharedGroupSession != nil {
		return *r.SharedGroupSession
	}
	return true
}

func Default() Config {
	return Config{
		Ollama: OllamaConfig{
			URL:            "http://localhost:11434",
			Model:          "llama3.2",
			TimeoutSeconds: 120,
			Temperature:    0.0,
		},
		TestCasesDir: "testcases",
		Git: GitConfig{
			Depth: 1,
		},
		Browser: BrowserConfig{
			Engine:             EngineLightpanda,
			Headless:           true,
			ViewportWidth:      1280,
			ViewportHeight:     800,
			StepTimeoutSeconds: 15,
			ScreenshotDir:      "reports/screenshots",
		},
		Runner: RunnerConfig{
			MaxSteps:          15,
			WaitAfterActionMs: 500,
			Concurrency:       1,
		},
		Report: ReportConfig{
			Dir:     "reports",
			Formats: []string{"html", "json"},
		},
		Server: ServerConfig{
			Addr: "127.0.0.1:8080",
		},
		Notifications: NotificationsConfig{
			GoogleChat: GoogleChatConfig{
				Mode:           "per_test",
				On:             "failure",
				TimeoutSeconds: 10,
			},
		},
		Visual: VisualConfig{
			BaselineDir: "baselines",
			DiffDir:     "reports/diffs",
			Threshold:   0.01,
		},
	}
}

// Load reads YAML configuration from path, overlaying values onto defaults.
// If explicit is false and path does not exist, defaults are returned silently.
func Load(path string, explicit bool) (Config, error) {
	cfg := Default()

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !explicit {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %q: %w", path, err)
	}

	// Silently load default .env if present before expanding ${VAR} placeholders.
	_ = LoadEnvFile(".env", false)
	data = ExpandEnvPlaceholders(data)

	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %q: %w", path, err)
	}

	if strings.TrimSpace(cfg.EnvFile) != "" {
		if err := LoadEnvFile(cfg.EnvFile, true); err != nil {
			return cfg, err
		}
		data = ExpandEnvPlaceholders(data)
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return cfg, fmt.Errorf("re-parse config %q: %w", path, err)
		}
	}

	cfg.applyDefaults()
	return cfg, nil
}

func (c *Config) applyDefaults() {
	d := Default()
	if c.Ollama.URL == "" {
		c.Ollama.URL = d.Ollama.URL
	}
	if c.Ollama.Model == "" {
		c.Ollama.Model = d.Ollama.Model
	}
	if c.Ollama.TimeoutSeconds <= 0 {
		c.Ollama.TimeoutSeconds = d.Ollama.TimeoutSeconds
	}
	if c.TestCasesDir == "" {
		c.TestCasesDir = d.TestCasesDir
	}
	c.Browser.Engine = c.Browser.NormalizedEngine()
	if c.Browser.ViewportWidth <= 0 {
		c.Browser.ViewportWidth = d.Browser.ViewportWidth
	}
	if c.Browser.ViewportHeight <= 0 {
		c.Browser.ViewportHeight = d.Browser.ViewportHeight
	}
	if c.Browser.StepTimeoutSeconds <= 0 {
		c.Browser.StepTimeoutSeconds = d.Browser.StepTimeoutSeconds
	}
	if strings.TrimSpace(c.Browser.ScreenshotDir) == "" {
		c.Browser.ScreenshotDir = d.Browser.ScreenshotDir
	}
	if c.Runner.MaxSteps <= 0 {
		c.Runner.MaxSteps = d.Runner.MaxSteps
	}
	if c.Runner.WaitAfterActionMs < 0 {
		c.Runner.WaitAfterActionMs = d.Runner.WaitAfterActionMs
	}
	if c.Runner.Concurrency <= 0 {
		c.Runner.Concurrency = d.Runner.Concurrency
	}
	if strings.TrimSpace(c.Report.Dir) == "" {
		c.Report.Dir = d.Report.Dir
	}
	if len(c.Report.Formats) == 0 {
		c.Report.Formats = d.Report.Formats
	}
	if strings.TrimSpace(c.Server.Addr) == "" {
		c.Server.Addr = d.Server.Addr
	}
	c.Notifications.GoogleChat.Mode = c.Notifications.GoogleChat.NormalizedMode()
	c.Notifications.GoogleChat.On = c.Notifications.GoogleChat.NormalizedOn()
	if c.Notifications.GoogleChat.TimeoutSeconds <= 0 {
		c.Notifications.GoogleChat.TimeoutSeconds = d.Notifications.GoogleChat.TimeoutSeconds
	}
	if strings.TrimSpace(c.Visual.BaselineDir) == "" {
		c.Visual.BaselineDir = d.Visual.BaselineDir
	}
	if strings.TrimSpace(c.Visual.DiffDir) == "" {
		c.Visual.DiffDir = d.Visual.DiffDir
	}
	if c.Visual.Threshold < 0 {
		c.Visual.Threshold = d.Visual.Threshold
	}
}
