package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"testo/internal/browser"
	"testo/internal/config"
	"testo/internal/gitsync"
	"testo/internal/notify"
	"testo/internal/ollama"
	"testo/internal/report"
	"testo/internal/runner"
	"testo/internal/server"
	"testo/internal/testcase"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "run":
		err = cmdRun(args)
	case "sync":
		err = cmdSync(args)
	case "serve":
		err = cmdServe(args)
	case "list":
		err = cmdList(args)
	case "check":
		err = cmdCheck(args)
	case "init":
		err = cmdInit(args)
	case "version", "-v", "--version":
		fmt.Printf("testo %s\n", version)
		return
	case "help", "-h", "--help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", cmd)
		usage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`Testo — browser-based CLI testing powered by local Ollama

Usage:
  testo init                   Create default testo.yaml and sample testcases/example.md
  testo sync [flags]           Clone or pull test cases from the configured Git repository
  testo list [flags] [path]    List discovered Markdown test cases
  testo check [flags]          Verify local Ollama connectivity and model availability
  testo run [flags] [path]     Run Markdown test cases (defaults to testcases_dir in testo.yaml)
  testo serve [flags]          Start local web dashboard server to browse/run tests and view graphs
  testo version                Print Testo version

Common flags:
  --config <path>              Path to YAML config file (default: testo.yaml)
  --env-file <path>            Load environment variables from a .env file before reading config
  --model <name>               Override Ollama model from config
  --ollama-url <url>           Override Ollama base URL from config
  --browser <engine>           Override browser engine (chromium, chrome-headless-shell, lightpanda, obscura, moli, cdp)
  --cdp-url <url>              Override CDP WebSocket/HTTP URL
  --browser-path <path>        Override browser binary executable path
  --group <name>               Filter test cases by subfolder group (supports nested groups, e.g. checkout/payments)
  --google-chat-webhook <url>  Google Chat incoming webhook URL (or set TESTO_GOOGLE_CHAT_WEBHOOK)
  --google-chat-on <event>     When to notify Google Chat: failure (default) or all
  --git-repo <url>             Override git.repo_url for test cases (or set TESTO_GIT_REPO)
  --git-branch <name>          Override git.branch for test cases
`)
}

type commonFlags struct {
	configPath        string
	configExplicit    bool
	envFile           string
	model             string
	ollamaURL         string
	browserEngine     string
	cdpURL            string
	browserPath       string
	group             string
	googleChatWebhook string
	googleChatOn      string
	gitRepo           string
	gitBranch         string
}

func registerCommonFlags(fs *flag.FlagSet) *commonFlags {
	cf := &commonFlags{}
	fs.StringVar(&cf.configPath, "config", config.DefaultFile, "Path to YAML config file")
	fs.StringVar(&cf.envFile, "env-file", "", "Load environment variables from a .env file")
	fs.StringVar(&cf.model, "model", "", "Override Ollama model")
	fs.StringVar(&cf.ollamaURL, "ollama-url", "", "Override Ollama base URL")
	fs.StringVar(&cf.browserEngine, "browser", "", "Override browser engine (chromium, chrome-headless-shell, lightpanda, obscura, moli, cdp)")
	fs.StringVar(&cf.cdpURL, "cdp-url", "", "Override CDP WebSocket/HTTP URL")
	fs.StringVar(&cf.browserPath, "browser-path", "", "Override browser binary executable path")
	fs.StringVar(&cf.group, "group", "", "Filter test cases by subfolder group")
	fs.StringVar(&cf.googleChatWebhook, "google-chat-webhook", "", "Google Chat incoming webhook URL for alerts")
	fs.StringVar(&cf.googleChatOn, "google-chat-on", "", "When to send Google Chat alerts: failure (default) or all")
	fs.StringVar(&cf.gitRepo, "git-repo", "", "Override git.repo_url for test cases")
	fs.StringVar(&cf.gitBranch, "git-branch", "", "Override git.branch for test cases")
	return cf
}

func loadConfig(fs *flag.FlagSet, cf *commonFlags) (config.Config, error) {
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			cf.configExplicit = true
		}
	})
	if cf.envFile != "" {
		if err := config.LoadEnvFile(cf.envFile, true); err != nil {
			return config.Config{}, err
		}
	}
	cfg, err := config.Load(cf.configPath, cf.configExplicit)
	if err != nil {
		return cfg, err
	}
	if cf.model != "" {
		cfg.Ollama.Model = cf.model
	}
	if cf.ollamaURL != "" {
		cfg.Ollama.URL = cf.ollamaURL
	}
	if cf.browserEngine != "" {
		cfg.Browser.Engine = cf.browserEngine
	}
	if cf.cdpURL != "" {
		cfg.Browser.CDPURL = cf.cdpURL
	}
	if cf.browserPath != "" {
		cfg.Browser.ExecutablePath = cf.browserPath
	}
	if envWebhook := os.Getenv("TESTO_GOOGLE_CHAT_WEBHOOK"); envWebhook != "" && cf.googleChatWebhook == "" {
		cf.googleChatWebhook = envWebhook
	}
	if cf.googleChatWebhook != "" {
		cfg.Notifications.GoogleChat.WebhookURL = cf.googleChatWebhook
	}
	if cf.googleChatOn != "" {
		cfg.Notifications.GoogleChat.On = cf.googleChatOn
	}
	cfg.Notifications.GoogleChat.On = cfg.Notifications.GoogleChat.NormalizedOn()
	if envRepo := os.Getenv("TESTO_GIT_REPO"); envRepo != "" && cf.gitRepo == "" {
		cf.gitRepo = envRepo
	}
	if cf.gitRepo != "" {
		cfg.Git.RepoURL = cf.gitRepo
	}
	if cf.gitBranch != "" {
		cfg.Git.Branch = cf.gitBranch
	}
	cfg.Browser.Engine = cfg.Browser.NormalizedEngine()
	cfg.Notifications.GoogleChat.Mode = cfg.Notifications.GoogleChat.NormalizedMode()
	return cfg, nil
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cf := registerCommonFlags(fs)
	var headlessOverride string
	var sharedSessionOverride string
	var reportDirOverride string
	var reportFormatOverride string
	var verbose bool
	var maxSteps int
	var concurrency int
	var enableVisual bool
	var updateBaselines bool
	fs.StringVar(&headlessOverride, "headless", "", "Override headless browser mode (true/false)")
	fs.StringVar(&sharedSessionOverride, "shared-session", "", "Share one browser session per group (true/false)")
	fs.IntVar(&concurrency, "concurrency", 0, "Number of parallel worker goroutines across groups/isolated tests")
	fs.BoolVar(&enableVisual, "visual", false, "Enable PNG visual regression diffing (requires non-layoutless browser like chromium)")
	fs.BoolVar(&updateBaselines, "update-baselines", false, "Update baseline PNG screenshots for visual diffing")
	fs.StringVar(&reportDirOverride, "report-dir", "", "Override report output directory (default: reports)")
	fs.StringVar(&reportFormatOverride, "report-format", "", "Override report formats (comma-separated: html,json)")
	fs.BoolVar(&verbose, "verbose", false, "Print each LLM step and thought")
	fs.IntVar(&maxSteps, "max-steps", 0, "Override max steps per test case")

	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := loadConfig(fs, cf)
	if err != nil {
		return err
	}
	if reportDirOverride != "" {
		cfg.Report.Dir = reportDirOverride
	}
	if concurrency > 0 {
		cfg.Runner.Concurrency = concurrency
	}
	if enableVisual || updateBaselines {
		cfg.Visual.Enabled = true
	}
	if updateBaselines {
		cfg.Visual.UpdateBaselines = true
	}
	if sharedSessionOverride != "" {
		switch strings.ToLower(sharedSessionOverride) {
		case "true", "1", "yes":
			v := true
			cfg.Runner.SharedGroupSession = &v
		case "false", "0", "no":
			v := false
			cfg.Runner.SharedGroupSession = &v
		default:
			return fmt.Errorf("invalid --shared-session value %q (use true or false)", sharedSessionOverride)
		}
	}
	if reportFormatOverride != "" {
		parts := strings.Split(reportFormatOverride, ",")
		formats := make([]string, 0, len(parts))
		for _, p := range parts {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				formats = append(formats, trimmed)
			}
		}
		if len(formats) > 0 {
			cfg.Report.Formats = formats
		}
	}
	if headlessOverride != "" {
		switch strings.ToLower(headlessOverride) {
		case "true", "1", "yes":
			cfg.Browser.Headless = true
		case "false", "0", "no":
			cfg.Browser.Headless = false
		default:
			return fmt.Errorf("invalid --headless value %q (use true or false)", headlessOverride)
		}
	}
	if maxSteps > 0 {
		cfg.Runner.MaxSteps = maxSteps
	}
	if concurrency > 0 {
		cfg.Runner.Concurrency = concurrency
	}
	if enableVisual || updateBaselines {
		cfg.Visual.Enabled = true
	}
	if updateBaselines {
		cfg.Visual.UpdateBaselines = true
	}
	if sharedSessionOverride != "" {
		switch strings.ToLower(sharedSessionOverride) {
		case "true", "1", "yes":
			v := true
			cfg.Runner.SharedGroupSession = &v
		case "false", "0", "no":
			v := false
			cfg.Runner.SharedGroupSession = &v
		default:
			return fmt.Errorf("invalid --shared-session value %q (use true or false)", sharedSessionOverride)
		}
	}

	target := cfg.TestCasesDir
	if fs.NArg() > 0 {
		target = fs.Arg(0)
	} else if cfg.Git.ShouldAutoSync() {
		resolved, syncErr := gitsync.Sync(context.Background(), cfg.Git, cfg.TestCasesDir)
		if syncErr != nil {
			return syncErr
		}
		target = resolved
	} else if cfg.Git.IsEnabled() {
		target = gitsync.ResolvedTestCasesDir(cfg.Git, cfg.TestCasesDir)
	}

	cases, err := testcase.Load(target)
	if err != nil {
		return err
	}
	if cf.group != "" {
		cases = testcase.FilterByGroup(cases, cf.group)
	}
	if len(cases) == 0 {
		if cf.group != "" {
			return fmt.Errorf("no .md test cases found in %q for group %q", target, cf.group)
		}
		return fmt.Errorf("no .md test cases found in %q", target)
	}

	if err := cfg.Notifications.GoogleChat.Validate(); err != nil {
		return err
	}

	ollamaClient := ollama.NewClient(
		cfg.Ollama.URL,
		cfg.Ollama.Model,
		time.Duration(cfg.Ollama.TimeoutSeconds)*time.Second,
		cfg.Ollama.Temperature,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if _, err := ollamaClient.Check(ctx); err != nil {
		return err
	}

	ctrl, err := browser.New(cfg.Browser)
	if err != nil {
		return err
	}
	defer ctrl.Close()

	r := runner.New(cfg, ctrl, ollamaClient)

	fmt.Printf("Running %d test case(s) with model %q at %s (browser: %s, shared_group_session: %v, concurrency: %d)\n", len(cases), cfg.Ollama.Model, cfg.Ollama.URL, ctrl.Engine(), cfg.Runner.ShareGroupSession(), cfg.Runner.Concurrency)

	hasGroups := false
	for _, tc := range cases {
		if tc.Group != "" {
			hasGroups = true
			break
		}
	}

	lastGroup := "__init__"
	var notifier *notify.GoogleChatNotifier
	if cfg.Notifications.GoogleChat.IsEnabled() {
		notifier = notify.NewGoogleChat(
			cfg.Notifications.GoogleChat.WebhookURL,
			time.Duration(cfg.Notifications.GoogleChat.TimeoutSeconds)*time.Second,
		)
	}

	results := r.RunAll(ctx, cases, cfg.Runner.Concurrency, func(res runner.Result) {
		if cfg.Runner.Concurrency <= 1 {
			if hasGroups && res.TestCase.Group != lastGroup {
				fmt.Printf("\nGroup: %s\n", testcase.GroupLabel(res.TestCase.Group))
				lastGroup = res.TestCase.Group
			} else if lastGroup == "__init__" {
				fmt.Println()
				lastGroup = res.TestCase.Group
			}
		} else if lastGroup == "__init__" {
			fmt.Println()
			lastGroup = ""
		}
		report.PrintResult(os.Stdout, res, verbose)
		if notifier != nil && cfg.Notifications.GoogleChat.NormalizedMode() == "per_test" {
			if !res.Passed || cfg.Notifications.GoogleChat.NormalizedOn() == "all" {
				if err := notifier.NotifyResult(ctx, res, cfg.Ollama.Model, ctrl.Engine()); err != nil {
					fmt.Fprintf(os.Stderr, "Warning: failed to send Google Chat notification: %v\n", err)
				}
			}
		}
	})

	_, failed := report.PrintSummary(os.Stdout, results)
	meta := report.ReportMeta{
		Timestamp:     time.Now(),
		Model:         cfg.Ollama.Model,
		OllamaURL:     cfg.Ollama.URL,
		BrowserEngine: ctrl.Engine(),
		Target:        target,
		GroupFilter:   cf.group,
	}
	written, repErr := report.WriteReports(cfg.Report.Dir, meta, results, true, cfg.Report.Formats)
	if repErr != nil {
		fmt.Fprintf(os.Stderr, "Warning: failed to write reports: %v\n", repErr)
	} else if len(written) > 0 {
		fmt.Printf("Reports saved: %s\n", strings.Join(written, ", "))
	}
	if notifier != nil && cfg.Notifications.GoogleChat.NormalizedMode() == "summary" && len(results) > 0 {
		repPath := ""
		for _, p := range written {
			if strings.HasSuffix(p, "report.html") {
				repPath = p
				break
			}
		}
		sendAll := cfg.Notifications.GoogleChat.NormalizedOn() == "all"
		if err := notifier.NotifyRunSummary(ctx, results, sendAll, cfg.Ollama.Model, ctrl.Engine(), repPath); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to send Google Chat summary notification: %v\n", err)
		}
	}
	if failed > 0 {
		_ = ctrl.Close()
		os.Exit(1)
	}
	return nil
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cf := registerCommonFlags(fs)
	var addrOverride string
	var headlessOverride string
	var sharedSessionOverride string
	var reportDirOverride string
	var authUser string
	var authPass string
	var concurrency int
	var enableVisual bool
	var updateBaselines bool
	fs.StringVar(&addrOverride, "addr", "", "Override server listen address (default: 127.0.0.1:8080)")
	fs.StringVar(&headlessOverride, "headless", "", "Override headless browser mode (true/false)")
	fs.StringVar(&sharedSessionOverride, "shared-session", "", "Share one browser session per group (true/false)")
	fs.IntVar(&concurrency, "concurrency", 0, "Number of parallel worker goroutines across groups/isolated tests")
	fs.BoolVar(&enableVisual, "visual", false, "Enable PNG visual regression diffing (requires non-layoutless browser like chromium)")
	fs.BoolVar(&updateBaselines, "update-baselines", false, "Update baseline PNG screenshots for visual diffing")
	fs.StringVar(&reportDirOverride, "report-dir", "", "Override report output directory")
	fs.StringVar(&authUser, "auth-user", "", "Enable login auth with this username (or set TESTO_AUTH_USER)")
	fs.StringVar(&authPass, "auth-pass", "", "Enable login auth with this password (or set TESTO_AUTH_PASS)")

	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := loadConfig(fs, cf)
	if err != nil {
		return err
	}
	if addrOverride != "" {
		cfg.Server.Addr = addrOverride
	}
	if envUser := os.Getenv("TESTO_AUTH_USER"); envUser != "" && authUser == "" {
		authUser = envUser
	}
	if envPass := os.Getenv("TESTO_AUTH_PASS"); envPass != "" && authPass == "" {
		authPass = envPass
	}
	if authUser != "" || authPass != "" {
		cfg.Server.Auth.Enabled = true
		if authUser != "" {
			cfg.Server.Auth.Username = authUser
		}
		if authPass != "" {
			cfg.Server.Auth.Password = authPass
		}
	}
	if headlessOverride != "" {
		switch strings.ToLower(headlessOverride) {
		case "true", "1", "yes":
			cfg.Browser.Headless = true
		case "false", "0", "no":
			cfg.Browser.Headless = false
		default:
			return fmt.Errorf("invalid --headless value %q (use true or false)", headlessOverride)
		}
	}
	if reportDirOverride != "" {
		cfg.Report.Dir = reportDirOverride
	}
	if concurrency > 0 {
		cfg.Runner.Concurrency = concurrency
	}
	if enableVisual || updateBaselines {
		cfg.Visual.Enabled = true
	}
	if updateBaselines {
		cfg.Visual.UpdateBaselines = true
	}
	if sharedSessionOverride != "" {
		switch strings.ToLower(sharedSessionOverride) {
		case "true", "1", "yes":
			v := true
			cfg.Runner.SharedGroupSession = &v
		case "false", "0", "no":
			v := false
			cfg.Runner.SharedGroupSession = &v
		default:
			return fmt.Errorf("invalid --shared-session value %q (use true or false)", sharedSessionOverride)
		}
	}
	if err := cfg.Browser.Validate(); err != nil {
		return err
	}
	if err := cfg.Notifications.GoogleChat.Validate(); err != nil {
		return err
	}
	if err := cfg.Git.Validate(); err != nil {
		return err
	}
	fmt.Printf("Google Chat alerts: %v (mode: %s, on: %s)\n", cfg.Notifications.GoogleChat.IsEnabled(), cfg.Notifications.GoogleChat.NormalizedMode(), cfg.Notifications.GoogleChat.NormalizedOn())
	if cfg.Git.IsEnabled() {
		fmt.Printf("Git repo: %s (branch: %s, subdir: %s, auto_sync: %v)\n", cfg.Git.RepoURL, cfg.Git.Branch, cfg.Git.Subdir, cfg.Git.ShouldAutoSync())
	} else {
		fmt.Println("Git repo: disabled")
	}
	if err := cfg.Server.Validate(); err != nil {
		return err
	}
	if err := cfg.Notifications.GoogleChat.Validate(); err != nil {
		return err
	}
	if err := cfg.Git.Validate(); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.Git.ShouldAutoSync() {
		if _, syncErr := gitsync.Sync(ctx, cfg.Git, cfg.TestCasesDir); syncErr != nil {
			return syncErr
		}
	}

	srv := server.New(cfg)
	fmt.Printf("Testo server listening on http://%s (auth: %v)\n", cfg.Server.Addr, cfg.Server.Auth.Enabled)
	fmt.Printf("Test cases: %s | Browser: %s | Model: %s\n", cfg.TestCasesDir, cfg.Browser.Engine, cfg.Ollama.Model)
	return srv.ListenAndServe(ctx, cfg.Server.Addr)
}

func cmdSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	cf := registerCommonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig(fs, cf)
	if err != nil {
		return err
	}
	if !cfg.Git.IsEnabled() {
		return fmt.Errorf("git.repo_url is not configured (set it in testo.yaml, --git-repo, or TESTO_GIT_REPO)")
	}
	if err := cfg.Git.Validate(); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	resolved, err := gitsync.Sync(ctx, cfg.Git, cfg.TestCasesDir)
	if err != nil {
		return err
	}
	fmt.Printf("Synced test cases from %s -> %s\n", cfg.Git.RepoURL, resolved)
	return nil
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	cf := registerCommonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig(fs, cf)
	if err != nil {
		return err
	}
	target := cfg.TestCasesDir
	if fs.NArg() > 0 {
		target = fs.Arg(0)
	} else if cfg.Git.ShouldAutoSync() {
		resolved, syncErr := gitsync.Sync(context.Background(), cfg.Git, cfg.TestCasesDir)
		if syncErr != nil {
			return syncErr
		}
		target = resolved
	} else if cfg.Git.IsEnabled() {
		target = gitsync.ResolvedTestCasesDir(cfg.Git, cfg.TestCasesDir)
	}
	cases, err := testcase.Load(target)
	if err != nil {
		return err
	}
	if cf.group != "" {
		cases = testcase.FilterByGroup(cases, cf.group)
	}
	if len(cases) == 0 {
		if cf.group != "" {
			fmt.Printf("No .md test cases found in %q for group %q\n", target, cf.group)
		} else {
			fmt.Printf("No .md test cases found in %q\n", target)
		}
		return nil
	}
	hasGroups := false
	for _, tc := range cases {
		if tc.Group != "" {
			hasGroups = true
			break
		}
	}
	lastGroup := "__init__"
	for _, tc := range cases {
		if hasGroups && tc.Group != lastGroup {
			if lastGroup != "__init__" {
				fmt.Println()
			}
			fmt.Printf("Group: %s\n", testcase.GroupLabel(tc.Group))
			lastGroup = tc.Group
		}
		urlPart := tc.URL
		if urlPart == "" {
			urlPart = cfg.Runner.BaseURL
		}
		label := tc.Name
		if tc.HasOrder {
			label = fmt.Sprintf("#%d %s", tc.Order, label)
		}
		if urlPart != "" {
			fmt.Printf("- %s (%s) -> %s\n", label, tc.FilePath, urlPart)
		} else {
			fmt.Printf("- %s (%s)\n", label, tc.FilePath)
		}
	}
	return nil
}

func cmdCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	cf := registerCommonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig(fs, cf)
	if err != nil {
		return err
	}

	client := ollama.NewClient(
		cfg.Ollama.URL,
		cfg.Ollama.Model,
		time.Duration(cfg.Ollama.TimeoutSeconds)*time.Second,
		cfg.Ollama.Temperature,
	)

	models, err := client.Check(context.Background())
	if err != nil {
		return err
	}

	fmt.Printf("Ollama reachable at %s\n", cfg.Ollama.URL)
	fmt.Printf("Configured model: %s\n", cfg.Ollama.Model)
	fmt.Printf("Browser engine: %s (layoutless: %v)\n", cfg.Browser.Engine, cfg.Browser.IsLayoutless())
	if err := cfg.Browser.Validate(); err != nil {
		return err
	}
	if err := cfg.Notifications.GoogleChat.Validate(); err != nil {
		return err
	}
	if err := cfg.Git.Validate(); err != nil {
		return err
	}
	fmt.Printf("Google Chat alerts: %v (mode: %s, on: %s)\n", cfg.Notifications.GoogleChat.IsEnabled(), cfg.Notifications.GoogleChat.NormalizedMode(), cfg.Notifications.GoogleChat.NormalizedOn())
	if cfg.Git.IsEnabled() {
		fmt.Printf("Git repo: %s (branch: %s, subdir: %s, auto_sync: %v)\n", cfg.Git.RepoURL, cfg.Git.Branch, cfg.Git.Subdir, cfg.Git.ShouldAutoSync())
	} else {
		fmt.Println("Git repo: disabled")
	}
	found := false
	for _, m := range models {
		if m == cfg.Ollama.Model || strings.HasPrefix(m, cfg.Ollama.Model+":") {
			found = true
			break
		}
	}
	if len(models) == 0 {
		fmt.Println("Available models: (none pulled yet)")
	} else {
		fmt.Printf("Available models: %s\n", strings.Join(models, ", "))
	}
	if !found {
		return fmt.Errorf("configured model %q not found locally (run `ollama pull %s`)", cfg.Ollama.Model, cfg.Ollama.Model)
	}
	fmt.Println("Status: OK")
	return nil
}

func cmdInit(_ []string) error {
	if err := writeIfMissing(config.DefaultFile, defaultYAML); err != nil {
		return err
	}
	samplePath := filepath.Join("testcases", "example.md")
	if err := writeIfMissing(samplePath, sampleTestCase); err != nil {
		return err
	}
	return nil
}

func writeIfMissing(path, content string) error {
	if _, err := os.Stat(path); err == nil {
		fmt.Printf("Exists (skipped): %s\n", path)
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	fmt.Printf("Created: %s\n", path)
	return nil
}

const defaultYAML = `ollama:
  url: "http://localhost:11434"
  model: "llama3.2"
  timeout_seconds: 120
  temperature: 0.0

testcases_dir: "testcases"

# Optional .env file loaded for ${VAR} / ${VAR:-default} expansion in testo.yaml and {{env.VAR}} in tests.
# env_file: ".env"

git:
  # Optional Git repository URL containing Markdown test cases (or set TESTO_GIT_REPO).
  repo_url: ""
  # Optional branch, tag, or commit ref to checkout.
  branch: ""
  # Optional subdirectory inside the repository containing test cases.
  subdir: ""
  # Automatically clone/pull before run, list, and serve (default true when repo_url is set).
  auto_sync: true
  # Shallow clone depth (0 performs a full clone).
  depth: 1

browser:
  # Supported engines: lightpanda (default), chromium, chrome-headless-shell, obscura, moli, cdp
  engine: "lightpanda"
  headless: true
  # Optional WebSocket/HTTP CDP endpoint (required for cdp; optional for lightpanda/obscura/moli).
  cdp_url: ""
  # Optional path to a pre-installed browser binary (Chromium, chrome-headless-shell, lightpanda, etc.).
  executable_path: ""
  # Optional extra CLI flags passed when launching a local browser binary.
  args: []
  # Skip pixel-layout checks and screenshots (auto-enabled for lightpanda, obscura, moli when omitted).
  # layoutless: false
  viewport_width: 1280
  viewport_height: 800
  step_timeout_seconds: 15
  screenshot_dir: "reports/screenshots"

runner:
  base_url: ""
  max_steps: 15
  wait_after_action_ms: 500
  # Share one browser session (cookies, storage, current page) across tests in each group.
  # Override per group with group.yaml (shared_session: false) or per test (session: false).
  shared_group_session: true
  # Number of parallel workers across independent groups and isolated tests (1 = sequential).
  concurrency: 1

report:
  # Directory where per-run HTML/JSON reports and latest summaries are always saved.
  dir: "reports"
  # Persist every run in history.json for trend graphs and run archive browsing.
  history: true
  formats:
    - "html"
    - "json"

server:
  addr: "127.0.0.1:8080"
  auth:
    enabled: false
    username: ""
    password: ""

notifications:
  google_chat:
    # Optional Google Chat incoming webhook URL (or set TESTO_GOOGLE_CHAT_WEBHOOK).
    webhook_url: ""
    # Auto-enabled when webhook_url is set unless explicitly false.
    # enabled: false
    # "per_test" posts on each test; "summary" posts once per run.
    mode: "per_test"
    # "failure" (default: only failed tests) or "all" (every execution, pass or fail).
    on: "failure"
    timeout_seconds: 10

visual:
  # Enable PNG visual regression diffing (requires a rendering browser like chromium).
  enabled: false
  baseline_dir: "baselines"
  diff_dir: "reports/diffs"
  # Allowed changed pixel ratio (0.01 = 1%).
  threshold: 0.01
  update_baselines: false
`

const sampleTestCase = `---
name: Example Domain Smoke Test
url: https://example.com
max_steps: 5
---
1. Open the page.
2. Verify the main heading says "Example Domain".

## Expected
- The page title or heading contains "Example Domain".
- There is a link for more information.
`
