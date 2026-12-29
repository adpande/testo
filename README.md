# Testo

[![Go 1.22+](https://img.shields.io/badge/Go-1.22+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Powered by Ollama](https://img.shields.io/badge/LLM-Local_Ollama-black)](https://ollama.com/)
[![Default Engine: Lightpanda](https://img.shields.io/badge/Browser-Lightpanda-22c55e)](https://lightpanda.io/)
[![Docs](https://img.shields.io/badge/Docs-GitHub_Pages-38bdf8)](https://adpande.github.io/testo/)

**Local-first, AI-powered browser QA testing in a single Go binary.**

Write plain-English test cases as Markdown files. **Testo** drives a lightweight or full headless browser (defaulting to **Lightpanda**) with your local **Ollama** LLM, manages browser sessions and parallel workers across suites, captures failure screenshots and visual diffs, archives timestamped HTML dashboards with interactive SVG graphs, runs scheduled suites from a built-in web UI, syncs tests from Git, and alerts Google Chat on failures—all with zero cloud dependencies.

---

## Key Capabilities

| Capability | What It Gives You |
|---|---|
| **Plain-English Markdown Tests** | One `.md` file per test with optional YAML frontmatter (`name`, `url`, `order`, `max_steps`, `session`, `parallel`, `visual`, `visual_threshold`). |
| **Local Ollama Agent Loop** | Compact DOM snapshots with numbered interactive elements (`data-testo-id`) keep small local models fast, accurate, and private. |
| **Multi-Engine Browser Support** | Defaults to **Lightpanda** (layoutless, AI-native, low RAM). Also supports **Chromium**, **Chrome Headless Shell**, **Obscura**, **Moli**, and any remote **CDP** endpoint. |
| **Grouped & Ordered Suites** | Organize tests in nested subfolders with numeric prefixes (`1_auth/1_login.md`, `2_profile.md`, `10_logout.md`) sorted numerically (`1` → `2` → `10`). |
| **Shared Group Sessions + Opt-Outs** | Tests in the same group share cookies, `localStorage`, and page state by default; opt out per test (`session: false`), per group (`group.yaml`), or globally. |
| **Group-Aware Parallel Execution** | Run independent groups and isolated tests concurrently (`--concurrency N`) while keeping shared-session tests sequential and respecting `parallel: false` opt-outs. |
| **Zero-Dependency Visual Diffing** | Pure Go PNG regression comparison against approved baselines with anti-aliasing tolerance, dimension checks, and highlighted magenta/grayscale diff images. |
| **Automatic Failure Screenshots** | Saves failure PNGs automatically under `reports/screenshots/` on rendering engines (`chromium`, `chrome-headless-shell`) and embeds them in reports and the dashboard. |
| **Timestamped Reports & Graphs** | Every run permanently archives `reports/runs/<YYYYMMDD-HHMMSS.mmm>/report.{html,json}` and appends to `reports/history.json` with Donut, Group, Duration, and Trend SVG charts. |
| **Built-In Web Dashboard (`testo serve`)** | Zero-dependency UI with **multi-select checkboxes & batch runs**, live progress, per-test execution history, timestamped run results, saved report browser, and optional login auth. |
| **Cron & Interval Scheduler** | Create persistent scheduled runs (`@every 30m`, `@hourly`, `0 9 * * 1-5`, etc.) targeting all tests, a group, or picked test cases right from the dashboard. |
| **Git Repository Sync** | Configure `git.repo_url` (plus `branch`, `subdir`, `depth`) to automatically clone/pull remote test suites via CLI (`testo sync`) or the dashboard **Sync Git** button. |
| **Google Chat Failure Alerts** | Send incoming webhook alerts on failure in `per_test` (immediate) or `summary` (digest) mode. |
| **Automated Cross-Platform Releases** | GitHub Actions pipeline auto-versions, tags, tests, and publishes static binaries for Linux, macOS, and Windows (`amd64`/`arm64`) when PRs merge to `main`. |

---

## Architecture

```mermaid
flowchart LR
    CLI["CLI (`testo run / list / sync / check`)"] --> Core["Config & Markdown Parser<br/>(`testo.yaml`, `group.yaml`, `*.md`)"]
    UI["Web Dashboard (`testo serve`)<br/>Auth · Multi-Select · History"] --> Core
    Sched["Cron Scheduler<br/>(`reports/schedules.json`)"] --> UI
    Git["Git Sync<br/>(`internal/gitsync`)"] --> Core

    Core --> Runner["Group-Aware Parallel Runner<br/>(`SessionSuite` · `parallel: false`)"]
    Runner --> Browser["Browser Controller (`go-rod` / CDP)<br/>Lightpanda · Chromium · Headless Shell<br/>Obscura · Moli · Remote CDP"]
    Runner <--> Ollama["Local Ollama<br/>`/api/chat` JSON Actions"]

    Runner --> Reports["Timestamped Reports & Graphs<br/>`reports/runs/<ts>/` · `history.json`"]
    Runner --> Visual["Visual Diffs & Screenshots<br/>`baselines/` · `reports/diffs/` · `screenshots/`"]
    Runner --> Notify["Google Chat Alerts<br/>(`per_test` / `summary`)"]
```

---

## Table of Contents

- [Prerequisites](#prerequisites)
- [Quick Start](#quick-start)
- [CLI Commands & Flags](#cli-commands--flags)
- [Configuration (`testo.yaml`)](#configuration-testoyaml)
- [Supported Browser Engines](#supported-browser-engines)
- [Markdown Test Cases, Grouping & Sessions](#markdown-test-cases-grouping--sessions)
- [Visual Regression Diffing](#visual-regression-diffing)
- [Reports & Graphs](#reports--graphs)
- [Web Dashboard, Scheduler & Auth (`testo serve`)](#web-dashboard-scheduler--auth-testo-serve)
- [Git Test Case Sync](#git-test-case-sync)
- [Google Chat Failure Notifications](#google-chat-failure-notifications)
- [How the Agent Loop Works](#how-the-agent-loop-works)
- [Project Structure](#project-structure)
- [Releasing on GitHub](#releasing-on-github)
- [Troubleshooting](#troubleshooting)
- [License](#license)

---

## Prerequisites

- **Go 1.22+** (only needed when building from source; prebuilt binaries are published on GitHub Releases)
- **Ollama** running locally at `http://localhost:11434` with a pulled model (e.g. `gemma4`, `llama3.2`, or `qwen2.5`)
- **Browser engine** (default: **Lightpanda**):
  ```bash
  # Lightpanda via Homebrew
  brew install lightpanda-io/browser/lightpanda
  ```
  *(Or tap first with `brew tap lightpanda-io/browser && brew install lightpanda`. Upgrade later with `brew upgrade lightpanda`.)*
  You can also use **Chromium** (auto-managed by `go-rod`), **Chrome Headless Shell**, **Obscura**, **Moli**, or any external **CDP** endpoint.

---

## Quick Start

1. **Install Lightpanda and pull an Ollama model:**
   ```bash
   brew install lightpanda-io/browser/lightpanda
   ollama serve
   ollama pull gemma4
   ```

2. **Download the latest release binary:**
   Grab the archive for your OS and architecture (Linux, macOS, or Windows — `amd64`/`arm64`) from **[GitHub Releases](https://github.com/adpande/testo/releases/latest)** and extract it. Each archive includes `testo` (or `testo.exe`), `testo.yaml`, `README.md`, `TEST_CASE_GUIDE.md`, and `LICENSE`.

   ```bash
   # Linux / macOS
   tar -xzf testo_*.tar.gz
   chmod +x testo
   ```

3. **Verify connectivity & configuration:**
   ```bash
   ./testo check
   ```

4. **List discovered test cases (with groups and numeric order):**
   ```bash
   ./testo list
   ```

5. **Run tests from the CLI:**
   ```bash
   # Run everything (default: Lightpanda + shared group sessions + saved reports)
   ./testo run --verbose

   # Run one file or one group
   ./testo run testcases/example.md --verbose
   ./testo run --group 1_auth --verbose

   # Run across 3 parallel workers
   ./testo run --concurrency 3 --verbose
   ```

6. **Launch the web dashboard & scheduler:**
   ```bash
   ./testo serve
   # Open http://127.0.0.1:8080
   ```

---

## CLI Commands & Flags

### Commands

| Command | Description |
|---|---|
| `testo init` | Creates default `testo.yaml` and sample `testcases/example.md` (skips existing files). |
| `testo sync [flags]` | Clones or pulls test cases from the configured `git.repo_url`. |
| `testo check [flags]` | Verifies Ollama reachability, model availability, browser/git/Google Chat config. |
| `testo list [flags] [path]` | Lists discovered `*.md` test cases grouped and ordered without launching a browser. |
| `testo run [flags] [path]` | Runs test cases under `path` (or a single `.md` file). Exits `1` if any test fails. |
| `testo serve [flags]` | Starts the web dashboard, batch runner, history viewer, and cron scheduler. |
| `testo version` | Prints the embedded release version (`-v`, `--version`). |
| `testo help` | Prints CLI usage (`-h`, `--help`). |

### Common Flags (`check`, `list`, `run`, `serve`, `sync`)

| Flag | Default | Description |
|---|---|---|
| `--config <path>` | `testo.yaml` | Path to YAML config file (errors if explicitly passed and missing). |
| `--env-file <path>` | *(`.env`)* | Load environment variables from a `.env` file before reading config. |
| `--model <name>` | *(from config)* | Override `ollama.model`. |
| `--ollama-url <url>` | *(from config)* | Override `ollama.url`. |
| `--browser <engine>` | *(from config)* | `lightpanda`, `chromium`, `chrome-headless-shell`, `obscura`, `moli`, or `cdp`. |
| `--cdp-url <url>` | *(from config)* | Override `browser.cdp_url` (`ws://`, `wss://`, or `http://`). |
| `--browser-path <path>` | *(from config)* | Override `browser.executable_path`. |
| `--group <name>` | *(all groups)* | Filter `list` / `run` to a subfolder group (includes nested subgroups). |
| `--google-chat-webhook <url>` | *(from config)* | Google Chat webhook URL for alerts (or `TESTO_GOOGLE_CHAT_WEBHOOK`). |
| `--google-chat-on <event>` | *(from config)* | When to notify Google Chat: `failure` (default) or `all`. |
| `--git-repo <url>` | *(from config)* | Override `git.repo_url` (or `TESTO_GIT_REPO`). |
| `--git-branch <name>` | *(from config)* | Override `git.branch`. |

### Execution Flags (`run` & `serve`)

| Flag | Applies To | Description |
|---|---|---|
| `--headless <true\|false>` | `run`, `serve` | Override headless browser mode (`true`/`false`, `1`/`0`, `yes`/`no`). |
| `--shared-session <true\|false>` | `run`, `serve` | Share one browser session per group (default `true`). |
| `--concurrency <n>` | `run`, `serve` | Parallel worker count across independent groups and isolated tests (default `1`). |
| `--visual` | `run`, `serve` | Enable PNG visual regression diffing (requires a rendering browser like `chromium`). |
| `--update-baselines` | `run`, `serve` | Overwrite approved baseline PNGs (implies `--visual`). |
| `--report-dir <path>` | `run`, `serve` | Override `report.dir` output folder (default `reports`). |
| `--report-format <list>` | `run` | Comma-separated formats (`html,json`). |
| `--max-steps <n>` | `run` | Override `runner.max_steps` per test case. |
| `--verbose` | `run` | Print each LLM step, target, error, and thought. |
| `--addr <host:port>` | `serve` | Override `server.addr` (default `127.0.0.1:8080`). |
| `--auth-user <user>` | `serve` | Enable login auth with this username (or `TESTO_AUTH_USER`). |
| `--auth-pass <pass>` | `serve` | Enable login auth with this password (or `TESTO_AUTH_PASS`). |

---

## Configuration (`testo.yaml`)

If `testo.yaml` is omitted and `--config` is not explicitly passed, Testo falls back to built-in defaults.

```yaml
ollama:
  url: "http://localhost:11434"
  model: "gemma4"
  timeout_seconds: 120
  temperature: 0.0

testcases_dir: "testcases"

# Optional .env file for ${VAR} / ${VAR:-default} expansion in testo.yaml and {{env.VAR}} in tests.
# env_file: ".env"

git:
  # Optional Git repository URL containing Markdown test cases (or TESTO_GIT_REPO).
  repo_url: ""
  branch: ""
  subdir: ""
  auto_sync: true
  depth: 1

browser:
  # Supported: lightpanda (default), chromium, chrome-headless-shell, obscura, moli, cdp
  engine: "lightpanda"
  headless: true
  cdp_url: ""
  executable_path: ""
  args: []
  # Auto-enabled for lightpanda, obscura, and moli when omitted.
  # layoutless: false
  viewport_width: 1280
  viewport_height: 800
  step_timeout_seconds: 15
  # Ignored on layoutless engines like lightpanda.
  screenshot_dir: "reports/screenshots"

runner:
  base_url: ""
  max_steps: 15
  wait_after_action_ms: 500
  # Override per group via group.yaml (`shared_session: false`) or per test (`session: false`).
  shared_group_session: true
  concurrency: 1

report:
  dir: "reports"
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
    webhook_url: ""
    # Auto-enabled when webhook_url is set unless explicitly false.
    # enabled: false
    # "per_test" (immediate) or "summary" (one digest per run)
    mode: "per_test"
    # "failure" (default: only failures) or "all" (pass and fail)
    on: "failure"
    timeout_seconds: 10

visual:
  enabled: false
  baseline_dir: "baselines"
  diff_dir: "reports/diffs"
  threshold: 0.01
  update_baselines: false
```

### Configuration Defaults Summary

| Key | Code Default | Notes |
|---|---|---|
| `env_file` | `""` | Optional `.env` file loaded before config parsing (a root `.env` is auto-loaded if present). Existing OS env vars always take precedence. |
| `ollama.url` | `http://localhost:11434` | Local or remote Ollama server URL. |
| `ollama.model` | `llama3.2` | Checked-in `testo.yaml` sets `gemma4`. |
| `ollama.timeout_seconds` | `120` | HTTP request timeout to Ollama. |
| `ollama.temperature` | `0.0` | Lower values yield more deterministic JSON actions. |
| `testcases_dir` | `testcases` | Scanned recursively; hidden directories (`.name`) are skipped. |
| `git.repo_url` | `""` | Remote repo to clone/pull test cases from. |
| `git.branch` / `subdir` | `""` | Optional branch/ref and subfolder (uses `.testo-git-repo/` when `subdir` is set). |
| `git.auto_sync` | *auto* | Defaults to `true` when `repo_url` is set. |
| `git.depth` | `1` | Shallow clone depth (`0` for full clone). |
| `browser.engine` | `lightpanda` | See [Supported Browser Engines](#supported-browser-engines). |
| `browser.layoutless` | *auto* | `true` for `lightpanda`, `obscura`, `moli`; `false` otherwise. |
| `browser.screenshot_dir` | `reports/screenshots` | Auto-saves failure PNGs on non-layoutless engines. |
| `runner.max_steps` | `15` | Default step budget per test case. |
| `runner.wait_after_action_ms` | `500` | Delay after each browser action before taking the next snapshot. |
| `runner.shared_group_session` | `true` | Share one browser session per group. |
| `runner.concurrency` | `1` | Parallel worker count across independent groups and isolated tests. |
| `report.dir` | `reports` | Always saves timestamped archives (`runs/<ts>/`) and latest reports. |
| `report.formats` | `["html", "json"]` | Formats generated on every run. |
| `server.addr` | `127.0.0.1:8080` | Listen address for `testo serve`. |
| `server.auth.enabled` | `false` | Protects dashboard, API, reports, and screenshots with login + Basic Auth. |
| `notifications.google_chat.mode` | `per_test` | `per_test` or `summary`. |
| `notifications.google_chat.on` | `failure` | `failure` (only failed tests) or `all` (every execution, pass or fail). |
| `visual.enabled` | `false` | Enables PNG regression diffing (rendering browsers only). |
| `visual.threshold` | `0.01` | Maximum allowed changed pixel ratio (`0.01` = 1%). |

### Environment Variables & `.env` Files

Testo automatically loads a `.env` file from the working directory (if present) or an explicit file via `env_file:` in `testo.yaml` / `--env-file <path>`, without overwriting variables already set in your OS environment.

- **In `testo.yaml`:** expand variables with `${VAR}` or `${VAR:-default}` (for example `base_url: "${APP_URL:-http://localhost:3000}"` or `webhook_url: "${TESTO_GOOGLE_CHAT_WEBHOOK}"`).
- **In test case `.md` files:** use `{{env.VAR_NAME}}` and `{{base_url}}` in `url` or instructions, and use relative paths like `url: /login` to join automatically against `runner.base_url`.

---

## Supported Browser Engines

| `browser.engine` | Aliases | How Testo Connects / Launches | Layoutless Default |
|---|---|---|---|
| `lightpanda` *(default)* | — | Connects to `cdp_url` if set; else starts `lightpanda serve` on a free port if found in `PATH`/`executable_path` (auto-stopped on exit); falls back to `ws://127.0.0.1:9222`. | `true` |
| `chromium` | `chrome` | Launches Chromium/Chrome via `go-rod` (auto-downloads Chromium if unset), or attaches to `cdp_url`. | `false` |
| `chrome-headless-shell` | `headless-shell`, `headless_shell` | Auto-detects `chrome-headless-shell` in `PATH` or uses `executable_path`; always headless. | `false` |
| `obscura` | — | Connects to `cdp_url` or `ws://127.0.0.1:9222`. | `true` |
| `moli` | — | Connects to `cdp_url` or `ws://127.0.0.1:9222`. | `true` |
| `cdp` | `remote` | Connects to any external WebSocket (`ws://`, `wss://`) or HTTP (`http://`) CDP endpoint. Requires `cdp_url`. | `false` |

In **layoutless mode**, Testo skips `getBoundingClientRect()` pixel checks, triggers DOM `.click()` and value/`input`/`change` events directly, ignores unsupported viewport overrides, and skips screenshot/visual diff capture.

---

## Markdown Test Cases, Grouping & Sessions

See **[TEST_CASE_GUIDE.md](TEST_CASE_GUIDE.md)** for full examples, action phrasing tips, and best practices for local Ollama models—or install the portable **[Testo Test Author Skill](skills/testo-test-author/SKILL.md)** in Claude or ChatGPT to generate valid test cases automatically.

```text
testcases/
├── example.md                  # group: (root)
├── 1_auth/
│   ├── group.yaml              # optional: shared_session, parallel
│   ├── 1_login.md              # order: #1 (shares group session)
│   ├── 2_profile.md            # order: #2 (continues logged-in session)
│   └── 3_invalid_login.md      # frontmatter: session: false, parallel: false
└── 2_checkout/
    ├── 1_cart.md               # runs in parallel with 1_auth when --concurrency > 1
    └── payments/
        └── 1_card.md           # group: 2_checkout/payments
```

- **Numeric ordering:** Prefixes like `1_`, `2_`, `10_` (or `01-`) sort numerically on both folders and filenames. Unindexed files run afterward alphabetically.
- **Session precedence:** test frontmatter `session` → folder `group.yaml` `shared_session` → global `runner.shared_group_session` / `--shared-session`.
- **Parallelism precedence:** test frontmatter `parallel` → folder `group.yaml` `parallel` → `true` (bounded by `runner.concurrency` / `--concurrency`). Tests/groups with `parallel: false` execute exclusively with no other unit running concurrently.
- **Keep non-test `.md` files outside `testcases/`** — every `*.md` inside `testcases/` is executed.

---

## Visual Regression Diffing

On rendering browsers (`chromium`, `chrome-headless-shell`, or rendering `cdp`), Testo can validate final page screenshots against approved baselines with pure Go PNG diffing:

```bash
# First run saves baseline PNGs to baselines/
./bin/testo run --browser chromium --visual --verbose

# Subsequent runs fail if changed pixels exceed threshold (default 1%)
# and write highlighted diff PNGs to reports/diffs/
./bin/testo run --browser chromium --visual --verbose

# Intentionally accept UI changes and refresh baselines
./bin/testo run --browser chromium --update-baselines
```

Override per test in frontmatter with `visual: true|false` and `visual_threshold: 0.02`.

---

## Reports & Graphs

Every CLI and server run **always archives a timestamped report** and appends to `reports/history.json` (no history truncation):

- `reports/runs/<YYYYMMDD-HHMMSS.mmm>/report.html` — self-contained interactive dashboard (zero CDN dependencies)
- `reports/runs/<YYYYMMDD-HHMMSS.mmm>/report.json` — structured JSON with step traces, timestamps, durations, and visual diff metadata
- `reports/report.html` & `reports/report.json` — always reflect the latest run

Charts included in every HTML report: **KPI Cards**, **Pass/Fail Donut Chart**, **Results by Group Stacked Bar Chart**, **Duration by Test Case Chart**, **Run History Trend Chart**, and a **Filterable Step Trace** with embedded failure screenshots.

---

## Web Dashboard, Scheduler & Auth (`testo serve`)

```bash
./bin/testo serve
# With optional login auth, parallel workers, and Chromium:
./bin/testo serve --addr 127.0.0.1:8080 --auth-user admin --auth-pass change-me --concurrency 2
```

### Dashboard Tabs
1. **Test Cases** — browse grouped/ordered tests, refresh live changes, filter/search, **select multiple tests with checkboxes for batch execution (`Run Selected`)**, or click any test case to inspect its instructions and **full pass/fail run history** with report and screenshot links.
2. **Run Results** — live progress bar, Stop Run control, execution timestamps (`Started` / `Finished` per run and per test), step-by-step LLM thoughts/errors, and inline failure screenshots.
3. **Reports & Graphs** — KPI cards, Donut/Group/Trend SVG charts, and a **Saved Run Reports** table linking to every archived HTML and JSON run.
4. **Schedules** — create persistent cron or `@every` schedules (presets or custom), pick **All tests**, a **Specific group**, or **Pick test cases** (with a one-click **Use checked from Test Cases** shortcut), and pause/resume/run-now/delete schedules. Stored in `reports/schedules.json`.

### REST API Endpoints

| Method & Path | Description |
|---|---|
| `POST /api/login` | Authenticate (`{"username","password"}`) and set `testo_session` HttpOnly cookie |
| `POST /api/logout` | Clear cookie and invalidate session |
| `GET /` | Web dashboard UI (redirects to `/login` when auth is enabled) |
| `GET /api/status` | Config summary, Ollama reachability, and active run progress |
| `GET /api/groups` | Discovered groups with counts (sorted numerically) |
| `GET /api/testcases?group=<name>` | Test cases with parsed metadata and instructions |
| `POST /api/run` | Start run (`{}`, `{"group":"..."}`, `{"id":"..."}`, or `{"ids":[...]}`) |
| `POST /api/stop` | Cancel active run |
| `GET /api/report` | Latest `reports/report.json` with history |
| `GET /api/runs` | Full archived run list (newest first) |
| `GET /api/testcase-history?id=<id>` | All past runs, pass/fail totals, timestamps, and links for one test case |
| `POST /api/sync` | Clone/pull latest test cases from `git.repo_url` |
| `GET /api/schedules` | List saved schedules |
| `POST /api/schedules` | Create a schedule (`{"name","schedule","group","ids"}`) |
| `POST /api/schedules/toggle` | Pause/resume a schedule (`{"id","enabled"}`) |
| `POST /api/schedules/run` | Trigger a schedule immediately (`{"id"}`) |
| `POST /api/schedules/delete` | Delete a schedule (`{"id"}`) |
| `GET /reports/*` | Static latest/archived HTML & JSON reports and screenshots |
| `GET /screenshots/*` | Static failure screenshots when `browser.screenshot_dir` is outside `report.dir` |

When `server.auth.enabled: true` (or `--auth-user`/`--auth-pass` / `TESTO_AUTH_USER`/`TESTO_AUTH_PASS`), all routes except `/login` and `/api/login` require either a valid session cookie or HTTP Basic Auth, using constant-time credential comparison (`crypto/subtle`).

---

## Git Test Case Sync

Point Testo at a remote repository containing your Markdown test suites:

```yaml
git:
  repo_url: "https://github.com/your-org/your-testcases.git"
  branch: "main"
  subdir: "e2e" # optional subfolder inside repo
  auto_sync: true
  depth: 1
```

Testo clones on first run (directly into `testcases_dir`, or into `.testo-git-repo/` when `subdir` is set) and fetches/fast-forward-pulls updates on subsequent runs. You can also sync manually via `./bin/testo sync` or the **Sync Git** button in `testo serve`.

---

## Google Chat Failure Notifications

```yaml
notifications:
  google_chat:
    webhook_url: "https://chat.googleapis.com/v1/spaces/SPACE_ID/messages?key=...&token=..."
    mode: "per_test" # or "summary"
    on: "failure"    # "failure" (only failures) or "all" (every pass & fail)
    timeout_seconds: 10
```

Or pass `TESTO_GOOGLE_CHAT_WEBHOOK` / `--google-chat-webhook` at runtime. Alerts are sent automatically from both `testo run` and `testo serve` (including scheduled runs).

---

## How the Agent Loop Works

1. Opens a browser page (shared per group by default, or isolated incognito/fresh page when opted out).
2. Navigates to `url` (or `runner.base_url`).
3. Snapshots the DOM, stamping visible interactive elements with `data-testo-id` and extracting visible page text.
4. Sends the instructions, compact action history, and snapshot to Ollama's `/api/chat` (`format: "json"`).
5. Executes the returned action (`navigate`, `click`, `type`, `press`, `wait`, `assert_pass`, or `assert_fail`).
6. Repeats until `assert_pass`, `assert_fail`, or `max_steps`. On `assert_pass`, runs visual diffing if enabled; on failure, captures a screenshot (if rendering engine) and triggers Google Chat alerts if configured.

---

## Project Structure

```text
testo/
├── .github/workflows/
│   └── release.yml            # Merge-to-main semver tagging, cross-compile & GitHub Release
├── cmd/testo/main.go          # CLI entrypoint (init, sync, check, list, run, serve, version)
├── internal/
│   ├── browser/browser.go     # Multi-engine launcher/CDP client, incognito isolation & snapshotter
│   ├── config/                # YAML config schema, defaults, validation & tests
│   ├── gitsync/               # Git repository clone/pull sync & tests
│   ├── notify/                # Google Chat incoming webhook notifier & tests
│   ├── ollama/client.go       # Local Ollama /api/chat and /api/tags HTTP client
│   ├── report/                # Terminal formatter, timestamped HTML/JSON reports & tests
│   ├── runner/                # Agent loop, SessionSuite, parallel planner, visual check & tests
│   ├── scheduler/             # 5-field cron/@every parser, persistent store, ticker & tests
│   ├── server/                # Web dashboard UI, batch run API, history, auth & tests
│   ├── testcase/              # Markdown parser, group.yaml loader, numeric ordering & tests
│   └── visual/                # Zero-dependency PNG visual regression diffing & tests
├── skills/
│   └── testo-test-author/     # Portable SKILL.md for Claude, ChatGPT & coding agents
├── testcases/
│   └── example.md             # Sample Markdown test case
├── testo.yaml                 # Default configuration file
├── TEST_CASE_GUIDE.md         # Guide for writing Markdown test cases
├── LICENSE                    # Apache License 2.0
├── go.mod
├── .gitignore
└── README.md
```

---

## Releasing on GitHub

[.github/workflows/release.yml](.github/workflows/release.yml) automatically releases **only when a PR/branch is merged into `main`** (direct pushes and unmerged closed PRs are skipped):

- **Major bump:** PR label `major` / `release:major`, or PR title containing `BREAKING CHANGE` or `!:` (e.g. `feat!: ...`)
- **Minor bump:** PR label `minor` / `release:minor`, or PR title starting with `feat:`
- **Patch bump:** default for all other merged PRs

Each release runs `go vet ./...` and `go test -race ./...`, creates/pushes the annotated `vX.Y.Z` tag, builds static binaries with `-X main.version=<tag>` for Linux (`amd64`/`arm64`), macOS (`amd64`/`arm64`), and Windows (`amd64`/`arm64`), bundles `LICENSE`, `README.md`, `TEST_CASE_GUIDE.md`, and `testo.yaml`, generates `checksums.txt`, and publishes a GitHub Release. Manual tag builds are also available via **Actions → Release → Run workflow**.

---

## Troubleshooting

- **`no Go files in .` when running `go run .`** — Use `go run ./cmd/testo <command>` or build with `go build -o bin/testo ./cmd/testo`.
- **`go.sum` mismatch / missing module entry** — Run `go mod tidy` from the project root.
- **`connect to Ollama at http://localhost:11434`** — Start Ollama (`ollama serve`) and verify with `./bin/testo check`.
- **`configured model "<name>" not found locally`** — Run `ollama pull <model>` or pass `--model <installed-model>`.
- **`connect to lightpanda at ws://127.0.0.1:9222`** — Install Lightpanda (`brew install lightpanda-io/browser/lightpanda`), set `browser.executable_path`, or switch to `--browser chromium`.
- **No failure screenshots or visual diffs generated** — Lightpanda skips pixel rendering; run with `--browser chromium` (or `chrome-headless-shell`).

---

## License

Apache License 2.0 — see [LICENSE](LICENSE).

*(Lightpanda is licensed separately under AGPL-3.0; Testo does not bundle the Lightpanda binary and only connects to it over CDP when installed separately.)*
