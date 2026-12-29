# Testo

**Testo** is a command-line browser testing tool written in Go. You write plain-English test cases as Markdown files inside `testcases/`, and Testo drives a configurable headless or lightweight browser (defaulting to **Lightpanda**) using a local **Ollama** LLM.

---

## Table of Contents

- [Prerequisites](#prerequisites)
- [Quick Start](#quick-start)
- [CLI Commands & Flags](#cli-commands--flags)
- [Configuration (`testo.yaml`)](#configuration-testoyaml)
- [Supported Browser Engines](#supported-browser-engines)
- [Writing Markdown Test Cases](#writing-markdown-test-cases)
- [How It Works](#how-it-works)
- [Reports & Graphs](#reports--graphs)
- [Server Mode (`testo serve`)](#server-mode-testo-serve)
- [Google Chat Failure Notifications](#google-chat-failure-notifications)
- [Project Structure](#project-structure)
- [Troubleshooting](#troubleshooting)

---

## Prerequisites

- **Go 1.22+**
- **Ollama** installed and running locally at `http://localhost:11434` (with at least one model pulled, e.g. `gemma4` or `llama3.2`)
- **Browser engine** (default: **Lightpanda**):
  - **Lightpanda** via Homebrew:
    ```bash
    brew install lightpanda-io/browser/lightpanda
    ```
    *(Or tap first with `brew tap lightpanda-io/browser && brew install lightpanda`. Upgrade later with `brew upgrade lightpanda`.)*
  - Alternatively, use **Chromium** (auto-managed by `go-rod`), **Chrome Headless Shell**, **Obscura**, **Moli**, or any external **CDP** WebSocket endpoint.

---

## Quick Start

1. **Start Ollama and ensure your configured model is pulled:**
   ```bash
   ollama serve
   ollama pull gemma4
   ```

2. **Install dependencies, run unit tests, and build Testo:**
   ```bash
   go mod tidy
   go test ./...
   go build -o bin/testo ./cmd/testo
   ```
   *(You can also run without building first via `go run ./cmd/testo <command>`.)*

3. **Verify setup:**
   ```bash
   ./bin/testo check
   ```

4. **List discovered test cases:**
   ```bash
   ./bin/testo list
   ```

5. **Run all test cases:**
   ```bash
   ./bin/testo run --verbose
   ```

6. **Run a single test case file:**
   ```bash
   ./bin/testo run testcases/example.md --verbose
   ```

---

## CLI Commands & Flags

### Commands

| Command | Description |
|---|---|
| `testo init` | Creates a default `testo.yaml` and sample `testcases/example.md` (skips files that already exist). |
| `testo sync [flags]` | Clones or pulls test cases from the configured `git.repo_url`. |
| `testo check [flags]` | Verifies Ollama connectivity, confirms the configured model is pulled locally, and validates browser/git/alert config. |
| `testo list [flags] [path]` | Lists discovered `*.md` test cases without launching a browser (defaults to `testcases_dir`). |
| `testo run [flags] [path]` | Runs all `*.md` files under `path` (or a single `.md` file). Exits with status `1` if any test fails. |
| `testo serve [flags]` | Starts the local web dashboard server to browse grouped test cases, trigger runs, and view graphs. |
| `testo help` | Prints CLI usage information (`-h`, `--help`). |

### Common Flags

Supported by `check`, `list`, and `run`:

| Flag | Default | Description |
|---|---|---|
| `--config <path>` | `testo.yaml` | Path to YAML config file. Errors if explicitly passed and missing. |
| `--model <name>` | *(from config)* | Override `ollama.model`. |
| `--ollama-url <url>` | *(from config)* | Override `ollama.url`. |
| `--browser <engine>` | *(from config)* | Override `browser.engine` (`lightpanda`, `chromium`, `chrome-headless-shell`, `obscura`, `moli`, `cdp`). |
| `--cdp-url <url>` | *(from config)* | Override `browser.cdp_url` (`ws://`, `wss://`, or `http://`). |
| `--browser-path <path>` | *(from config)* | Override `browser.executable_path`. |
| `--group <name>` | *(all groups)* | Filter `list` / `run` to a subfolder group (includes nested subgroups). |
| `--google-chat-webhook <url>` | *(from config)* | Send failure alerts to a Google Chat incoming webhook (or set `TESTO_GOOGLE_CHAT_WEBHOOK`). |
| `--git-repo <url>` | *(from config)* | Override `git.repo_url` for remote test cases (or set `TESTO_GIT_REPO`). |
| `--git-branch <name>` | *(from config)* | Override `git.branch` for remote test cases. |

### `run`-Only Flags

| Flag | Default | Description |
|---|---|---|
| `--headless <true\|false>` | *(from config)* | Override headless browser mode (`true`/`false`, `1`/`0`, `yes`/`no`). |
| `--shared-session <true\|false>` | *(from config)* | Share one browser session per group (`true`/`false`; default `true`). |
| `--concurrency <n>` | *(from config)* | Parallel worker count across groups and isolated tests (default `1`). |
| `--visual` | `false` | Enable PNG visual regression diffing (requires rendering browser like `chromium`). |
| `--update-baselines` | `false` | Overwrite baseline PNGs with the latest screenshots (implies `--visual`). |
| `--max-steps <n>` | *(from config)* | Override `runner.max_steps` per test case. |
| `--report-dir <path>` | *(from config)* | Override `report.dir` output folder (default: `reports`). |
| `--report-format <list>` | *(from config)* | Comma-separated report formats (`html`, `json`). |
| `--verbose` | `false` | Print each step's action, target, error (if any), and LLM thought. |

### Common Command Examples

```bash
# Default run (uses testo.yaml: Lightpanda + local Ollama)
./bin/testo run --verbose

# Run with Chromium in a visible browser window
./bin/testo run --browser chromium --headless=false --verbose

# Run with Chrome Headless Shell
./bin/testo run --browser chrome-headless-shell --verbose

# Connect to an already-running Lightpanda / Obscura / Moli / Chrome CDP endpoint
./bin/testo run --browser cdp --cdp-url ws://127.0.0.1:9222 --verbose

# Run a single group (including nested subgroups)
./bin/testo run --group auth --verbose
./bin/testo run --group checkout/payments --verbose
./bin/testo list --group checkout

# Override Ollama model for a single run
./bin/testo run --model qwen2.5 --max-steps 10

# Run with an alternate config file
./bin/testo run --config ci.yaml testcases/login.md
```

---

## Configuration (`testo.yaml`)

Testo reads `testo.yaml` from the current directory by default. If `testo.yaml` is missing and `--config` was not explicitly passed, built-in defaults are used.

```yaml
ollama:
  url: "http://localhost:11434"
  model: "gemma4"
  timeout_seconds: 120
  temperature: 0.0

testcases_dir: "testcases"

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
  # Optional WebSocket/HTTP CDP endpoint (required for `cdp`; optional for lightpanda, obscura, moli).
  cdp_url: ""
  # Optional path to a browser binary (lightpanda, Chrome, Chromium, chrome-headless-shell, etc.).
  executable_path: ""
  # Optional extra CLI flags passed when launching a local browser binary.
  args: []
  # Skip pixel-layout checks (getBoundingClientRect) and screenshots for layoutless engines.
  # Automatically enabled for lightpanda, obscura, and moli when omitted.
  # layoutless: false
  viewport_width: 1280
  viewport_height: 800
  step_timeout_seconds: 15
  # Optional directory to save PNG screenshots on test failure (ignored for layoutless engines).
  screenshot_dir: ""

runner:
  # Optional default base URL used if a test case omits `url` in frontmatter.
  base_url: ""
  max_steps: 15
  wait_after_action_ms: 500
  # Share one browser session (cookies, storage, current page) across tests in each group.
  # Override per group with `group.yaml` (`shared_session: false`) or per test (`session: false`).
  shared_group_session: true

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
    # Set enabled: true with username/password (or use --auth-user/--auth-pass or TESTO_AUTH_USER/TESTO_AUTH_PASS).
    enabled: false
    username: ""
    password: ""

notifications:
  google_chat:
    # Optional Google Chat incoming webhook URL (or set TESTO_GOOGLE_CHAT_WEBHOOK).
    webhook_url: ""
    # Auto-enabled when webhook_url is set unless explicitly false.
    # enabled: false
    # "per_test" posts immediately on each failed test; "summary" posts once per run with all failures.
    mode: "per_test"
    timeout_seconds: 10
```

### Key Reference

| Key | Code Fallback | Notes |
|---|---|---|
| `ollama.url` | `http://localhost:11434` | Local or remote Ollama base URL. |
| `ollama.model` | `llama3.2` | Configured as `gemma4` in the checked-in `testo.yaml`. |
| `ollama.timeout_seconds` | `120` | HTTP timeout for Ollama requests. |
| `ollama.temperature` | `0.0` | Lower values yield more deterministic JSON actions. |
| `testcases_dir` | `testcases` | Directory scanned recursively for `*.md` files (hidden subdirectories are skipped). |
| `git.repo_url` | `""` | Optional Git repository URL to clone/pull test cases from (or set `TESTO_GIT_REPO`). |
| `git.branch` | `""` | Optional branch/tag/ref to checkout. |
| `git.subdir` | `""` | Optional subdirectory inside the repo containing test cases (clones to `.testo-git-repo/` when set). |
| `git.auto_sync` | *auto* | Auto-sync before `run`, `list`, and `serve` when `repo_url` is set (default `true`). |
| `git.depth` | `1` | Shallow clone depth (`0` for full clone). |
| `browser.engine` | `lightpanda` | See [Supported Browser Engines](#supported-browser-engines). |
| `browser.headless` | `true` | Applies to `chromium`; `chrome-headless-shell` always runs headless. |
| `browser.cdp_url` | `""` | Overrides local launch when set; required for `engine: cdp`. |
| `browser.executable_path` | `""` | Explicit binary path; auto-detected in `PATH` when empty. |
| `browser.args` | `[]` | Extra CLI arguments appended when Testo launches a local browser. |
| `browser.layoutless` | *auto* | Defaults to `true` for `lightpanda`, `obscura`, `moli`; `false` otherwise. |
| `browser.viewport_width` | `1280` | Viewport width in pixels (ignored if unsupported in layoutless mode). |
| `browser.viewport_height` | `800` | Viewport height in pixels (ignored if unsupported in layoutless mode). |
| `browser.step_timeout_seconds` | `15` | Per-action and snapshot timeout. |
| `browser.screenshot_dir` | `reports/screenshots` | Automatically saves `<testcase-id>.png` on failure on non-layoutless engines (embedded in HTML reports and dashboard). |
| `runner.base_url` | `""` | Fallback start URL when a test case omits `url` in frontmatter. |
| `runner.max_steps` | `15` | Default step cap per test case. |
| `runner.wait_after_action_ms` | `500` | Pause after each browser action before taking the next snapshot. |
| `runner.shared_group_session` | `true` | Share one browser session per group (override via `group.yaml`, `session:` frontmatter, or `--shared-session`). |
| `runner.concurrency` | `1` | Parallel worker count across independent groups and isolated tests (shared-session tests within a group stay sequential). |
| `report.dir` | `reports` | Output folder for timestamped run archives (`runs/<run-id>/`) and latest reports. |
| `report.history` | `true` | Persists every run in `history.json` for trend graphs and run archive browsing. |
| `report.formats` | `["html", "json"]` | Formats generated on every run (`html`, `json`). |
| `server.addr` | `127.0.0.1:8080` | Default listen address for `testo serve`. |
| `server.auth.enabled` | `false` | Enables login page, session cookies, and Basic Auth protection for `testo serve`. |
| `server.auth.username` / `password` | `""` | Required when `server.auth.enabled` is `true` (or pass `--auth-user`/`--auth-pass` or env vars). |
| `notifications.google_chat.webhook_url` | `""` | Google Chat incoming webhook URL (or set `TESTO_GOOGLE_CHAT_WEBHOOK`). |
| `notifications.google_chat.enabled` | *auto* | Enabled automatically when `webhook_url` is set unless explicitly `false`. |
| `notifications.google_chat.mode` | `per_test` | `per_test` (immediate alert per failure) or `summary` (one digest per run). |
| `notifications.google_chat.timeout_seconds` | `10` | HTTP timeout for webhook requests. |
| `visual.enabled` | `false` | Enables PNG visual regression diffing (override per test with `visual: true\|false` or `--visual`). |
| `visual.baseline_dir` | `baselines` | Folder storing approved baseline PNG screenshots. |
| `visual.diff_dir` | `reports/diffs` | Folder storing `.actual.png` and highlighted `.diff.png` outputs. |
| `visual.threshold` | `0.01` | Maximum allowed changed pixel ratio (`0.01` = 1%; override per test with `visual_threshold:`). |
| `visual.update_baselines` | `false` | Overwrite baseline PNGs with the latest run screenshots. |

---

## Supported Browser Engines

| `browser.engine` | Aliases | Launch / Connection Behavior | Layoutless Default |
|---|---|---|---|
| `lightpanda` *(default)* | — | If `cdp_url` is set, connects directly. Otherwise, if `lightpanda` is in `PATH` or `executable_path`, starts `lightpanda serve` on a free local port and shuts it down on exit. Falls back to `ws://127.0.0.1:9222`. | `true` |
| `chromium` | `chrome` | Launches Chromium/Chrome via `go-rod` (auto-downloads Chromium if no binary path is set), or attaches to `cdp_url`. | `false` |
| `chrome-headless-shell` | `headless-shell`, `headless_shell` | Auto-detects `chrome-headless-shell` in `PATH` or uses `executable_path`; runs headless. | `false` |
| `obscura` | — | Connects to `cdp_url` or default `ws://127.0.0.1:9222`. | `true` |
| `moli` | — | Connects to `cdp_url` or default `ws://127.0.0.1:9222`. | `true` |
| `cdp` | `remote` | Connects to any external/remote WebSocket (`ws://`, `wss://`) or HTTP (`http://`) CDP endpoint. Requires `cdp_url`. | `false` |

### What Layoutless Mode Does

Engines like Lightpanda, Obscura, and Moli skip pixel layout and rendering to keep memory and startup overhead low. When `layoutless` is active, Testo automatically:

1. Checks `hidden`, `aria-hidden`, and CSS `display`/`visibility` instead of `getBoundingClientRect()`.
2. Executes clicks via DOM `element.click()` and text input via `value` + `input`/`change` events instead of mouse coordinates.
3. Ignores unsupported `Emulation.setDeviceMetricsOverride` viewport errors.
4. Skips failure screenshot capture.

You can override this behavior explicitly in `testo.yaml` with `browser.layoutless: true` or `browser.layoutless: false`.

---

## Writing Markdown Test Cases

See the full **[Test Case Guide](TEST_CASE_GUIDE.md)** for copy-paste examples, action phrasing tips, and local Ollama best practices.

Place one `.md` file per test case inside `testcases/`. You can organize test cases into **groups** using folders (and nested subfolders); Testo runs them grouped and sorted, prints per-group headings and summary counts, and mirrors the group path for failure screenshots so identical filenames in different groups never collide.

```text
testcases/
├── example.md                 # group: (root)
├── 1_auth/
│   ├── 1_login.md             # group: 1_auth, order: #1
│   ├── 2_profile.md           # group: 1_auth, order: #2
│   └── 10_logout.md           # group: 1_auth, order: #10
└── 2_checkout/
    ├── 1_cart.md              # group: 2_checkout, order: #1
    └── payments/
        └── 1_card.md          # group: 2_checkout/payments, order: #1
```

Prefix filenames (or group folders) with a numeric index like `1_`, `2_`, `10_` (or `01-`) to control execution order numerically—so `2_profile.md` runs before `10_logout.md`. Unindexed files run after indexed files in alphabetical order. You can also set `order: 1` in frontmatter to override the filename prefix.

Run or list a specific group with `--group <name>` (e.g. `--group 2_checkout` includes `2_checkout/payments`), or pass the folder path directly (e.g. `./bin/testo run testcases/1_auth`). Hidden subdirectories (starting with `.`) are skipped.

### Format

Each file supports optional YAML frontmatter delimited by `---`:

```markdown
---
name: Valid Login
url: https://example.com/login
max_steps: 10
---
1. Enter `demo@example.com` into the email field.
2. Enter `secret123` into the password field.
3. Click the "Sign in" button.

## Expected
- Redirects to the dashboard page.
- Shows a "Welcome" heading.
```

### Frontmatter Fields

| Field | Required | Description |
|---|---|---|
| `name` | No | Human-readable test name. Defaults to the filename without `.md`. |
| `url` | No | Starting URL for the test. Falls back to `runner.base_url` if omitted. |
| `max_steps` | No | Overrides `runner.max_steps` for this test case only. |
| `order` | No | Numeric execution index overriding a filename prefix like `1_`. |
| `session` | No | `false` runs this test in a fresh isolated session; `true` forces sharing the group's session. |
| `parallel` | No | `false` runs this test exclusively (never concurrently with other units when `concurrency > 1`). |

### Group Browser Sessions & Parallelism (`group.yaml`)

By default (`runner.shared_group_session: true`), tests in the same group share one browser session (cookies, `localStorage`, and current page) so `2_profile.md` continues straight after `1_login.md`. Switching groups opens a fresh isolated session (incognito context on Chromium, fresh page fallback on layoutless engines like Lightpanda).

To disable sharing or parallel execution for a specific group (and nested subgroups), place a `group.yaml` inside that folder:

```yaml
# testcases/2_isolated/group.yaml
shared_session: false
parallel: false
```

**Precedence:** test case frontmatter (`session` / `parallel`) → folder `group.yaml` (`shared_session` / `parallel`) → global `runner.*` (or `--shared-session` / `--concurrency`).

Files without frontmatter are also valid; Testo treats the entire file body as plain-English instructions.

### Tips for Reliable Local LLM Runs

- State exact button labels, field placeholders, and expected text in quotes.
- Put clear pass/fail criteria under an `## Expected` section.
- Keep each `.md` file focused on one user flow so smaller local models finish cleanly within `max_steps`.

---

## How It Works

For each test case, Testo runs an agent loop:

1. Opens a page and navigates to `url` (or `runner.base_url`).
2. Takes a compact DOM snapshot, numbering visible interactive elements with `data-testo-id` and extracting visible page text.
3. Sends the test instructions, brief action history, and current snapshot to Ollama's `/api/chat` endpoint with `format: "json"`.
4. Executes the returned JSON action:
   - `navigate` — open URL (`value`)
   - `click` — click element by `target_id` (preferred) or CSS `selector`
   - `type` — fill input/textarea by `target_id` or `selector` with `value`
   - `press` — press `enter`, `tab`, `escape`, or `backspace` (`value`)
   - `wait` — pause for `value` milliseconds
   - `assert_pass` — mark test passed with summary `reason`
   - `assert_fail` — mark test failed with `reason`
5. Repeats until `assert_pass`, `assert_fail`, or `max_steps` is reached, then prints the result and summary (`X passed, Y failed`).

---

## Reports & Graphs

Every `testo run` and server run **always saves a permanent archive** under `reports/runs/<run-id>/` (`report.html` and `report.json`), updates the latest `reports/report.html` and `reports/report.json`, and appends the run to `reports/history.json` (never dropping old runs).

The HTML dashboard includes:
- **KPI Summary Cards** — total tests, passed, failed, pass rate %, and total duration.
- **Pass / Fail Donut Chart** — visual ratio for the run.
- **Results by Group Bar Chart** — stacked pass/fail bars per group folder (sorted numerically).
- **Duration by Test Case Chart** — execution time per test colored by status.
- **Run History Trend Chart** — pass rate % across all saved runs in `reports/history.json`.
- **Interactive Test Trace** — filter by status, group, or search text, and expand any test to inspect every LLM step, thought, error, and failure screenshot.

Open `reports/report.html` directly for the latest run, or browse any past run from `reports/runs/<run-id>/report.html` or the **Reports & Graphs** tab in `testo serve`. Control output folder/formats with `--report-dir` and `--report-format html,json`.

---

## Server Mode (`testo serve`)

Start a local web dashboard with zero extra dependencies:

```bash
./bin/testo serve
# or override the listen address / browser / model / session mode:
./bin/testo serve --addr 127.0.0.1:9090 --browser lightpanda --model gemma4 --shared-session=true
```

### `serve`-Specific Flags

| Flag | Default | Description |
|---|---|---|
| `--addr <host:port>` | *(from config)* | Override `server.addr` (default: `127.0.0.1:8080`). |
| `--headless <true\|false>` | *(from config)* | Override headless browser mode. |
| `--shared-session <true\|false>` | *(from config)* | Share one browser session per group (`true`/`false`; default `true`). |
| `--report-dir <path>` | *(from config)* | Override `report.dir` output folder. |
| `--auth-user <user>` | *(from config)* | Enable login auth with this username (or set `TESTO_AUTH_USER`). |
| `--auth-pass <pass>` | *(from config)* | Enable login auth with this password (or set `TESTO_AUTH_PASS`). |

Open `http://127.0.0.1:8080` in your browser to:
- Browse all grouped and numerically ordered test cases (with live reload when you edit `.md` files), and click any test case to inspect its instructions and full pass/fail history across all previous runs.
- Run all tests, a single group, an individual test case, or check multiple tests with checkboxes and click **Run Selected**, and stop an active run.
- Watch live progress, inspect step-by-step LLM traces, and view Pass/Fail, Group, and History Trend graphs.

### Server API Endpoints

| Method & Path | Description |
|---|---|
| `POST /api/login` | Authenticate with `{"username","password"}` and set `testo_session` cookie |
| `POST /api/logout` | Clear session cookie and invalidate session |
| `GET /` | Web dashboard UI (redirects to `/login` when auth is enabled) |
| `GET /api/status` | Config summary, Ollama reachability, and active run progress |
| `GET /api/groups` | Discovered groups with test counts |
| `GET /api/testcases?group=<name>` | Test cases with parsed metadata and Markdown instructions |
| `POST /api/run` | Start a run (`{}` for all, `{"group":"1_auth"}`, `{"id":"1_auth/1_login"}`, or `{"ids":["1_auth/1_login","2_checkout/1_cart"]}`) |
| `POST /api/stop` | Cancel the currently running test execution |
| `GET /api/report` | Latest `reports/report.json` including history |
| `GET /api/runs` | Full list of saved historical runs (newest first) with HTML/JSON paths |
| `GET /api/testcase-history?id=<id>` | All previous runs (pass/fail, timestamps, duration, reason, report link) for one test case |
| `POST /api/sync` | Clone or pull latest test cases from the configured `git.repo_url` |
| `GET /api/schedules` | List saved scheduled runs (`reports/schedules.json`) |
| `POST /api/schedules` | Create a scheduled run (`{"name","schedule","group","ids"}`) |
| `POST /api/schedules/toggle` | Pause or resume a schedule (`{"id","enabled"}`) |
| `POST /api/schedules/run` | Trigger a scheduled run immediately (`{"id"}`) |
| `POST /api/schedules/delete` | Delete a schedule (`{"id"}`) |
| `GET /reports/*` | Static access to latest and archived (`runs/<run-id>/`) reports and screenshots |

### Optional Server Login Authentication

Enable login authentication in `testo.yaml`:

```yaml
server:
  addr: "127.0.0.1:8080"
  auth:
    enabled: true
    username: "admin"
    password: "change-me"
```

Or pass credentials at launch via flags / environment variables (without storing passwords in `testo.yaml`):

```bash
./bin/testo serve --auth-user admin --auth-pass change-me
# or
TESTO_AUTH_USER=admin TESTO_AUTH_PASS=change-me ./bin/testo serve
```

When enabled, the dashboard redirects to `/login`, protects all `/api/*`, `/reports/*`, and `/screenshots/*` routes (returning `401` for unauthenticated API calls), uses HttpOnly random session cookies with constant-time credential comparison, and also accepts HTTP Basic Auth for API scripts.

---

## Google Chat Failure Notifications

Send automatic alerts to a Google Chat Space whenever a test fails using an incoming webhook:

```yaml
notifications:
  google_chat:
    webhook_url: "https://chat.googleapis.com/v1/spaces/SPACE_ID/messages?key=...&token=..."
    # "per_test" (default: post immediately on each failure) or "summary" (one digest per run)
    mode: "per_test"
    timeout_seconds: 10
```

You can also avoid putting the webhook URL in `testo.yaml`:

```bash
TESTO_GOOGLE_CHAT_WEBHOOK="https://chat.googleapis.com/v1/spaces/..." ./bin/testo run
# or
./bin/testo run --google-chat-webhook "https://chat.googleapis.com/v1/spaces/..."
```

Both `testo run` and `testo serve` send alerts automatically when `webhook_url` is configured (unless `enabled: false`).

---

## Project Structure

```text
testo/
├── cmd/testo/main.go          # CLI entrypoint (init, check, list, run, serve)
├── internal/
│   ├── browser/browser.go     # Browser engine launcher/CDP client, incognito isolation & DOM snapshotter
│   ├── config/
│   │   ├── config.go          # YAML config schema, defaults, and validation
│   │   └── config_test.go     # Config unit tests
│   ├── gitsync/
│   │   ├── gitsync.go         # Git repository clone/pull sync for remote test cases
│   │   └── gitsync_test.go    # Git sync unit tests
│   ├── notify/
│   │   ├── googlechat.go      # Google Chat incoming webhook failure notifier
│   │   └── googlechat_test.go # Notifier unit tests
│   ├── ollama/client.go       # Local Ollama /api/chat and /api/tags HTTP client
│   ├── report/
│   │   ├── html.go            # Timestamped HTML/JSON report generator & history archive
│   │   ├── report.go          # Terminal step trace and summary formatter
│   │   └── report_test.go     # Report & archive unit tests
│   ├── runner/
│   │   ├── runner.go          # Step-by-step LLM agent loop & group SessionSuite
│   │   └── runner_test.go     # Session precedence unit tests
│   ├── scheduler/
│   │   ├── cron.go            # Zero-dependency 5-field cron & @every parser
│   │   ├── store.go           # Persistent schedule store & background ticker
│   │   └── cron_test.go       # Cron & schedule store unit tests
│   ├── server/
│   │   ├── auth.go            # Login page, HttpOnly sessions & Basic Auth middleware
│   │   ├── server.go          # Web dashboard UI, batch run API & per-test history
│   │   └── server_test.go     # Server, batch run, auth & history unit tests
│   ├── testcase/
│   │   ├── testcase.go        # Markdown test case scanner, group.yaml & numeric ordering
│   │   └── testcase_test.go   # Test case parser, grouping & session override unit tests
│   └── visual/
│       ├── diff.go            # Zero-dependency PNG visual regression diffing
│       └── diff_test.go       # Visual diff unit tests
├── testcases/
│   └── example.md             # Sample Markdown test case
├── testo.yaml                 # Local configuration file
├── TEST_CASE_GUIDE.md         # Guide for writing Markdown test cases
├── go.mod
├── .gitignore
└── README.md
```

---

## Releasing on GitHub

Releases are automated by [.github/workflows/release.yml](.github/workflows/release.yml) and trigger **only when a pull request/branch is merged into `main`** (direct pushes and unmerged closed PRs do not release).

Semantic versioning and Git tagging are computed automatically from the latest `v*.*.*` tag (starting at `v0.0.1` if none exists yet):
- **Major bump** — PR label `major` / `release:major`, or PR title containing `BREAKING CHANGE` or `!:` (e.g. `feat!: ...`)
- **Minor bump** — PR label `minor` / `release:minor`, or PR title starting with `feat:`
- **Patch bump** — default for all other merged PRs

The workflow runs `go vet ./...` and `go test -race ./...`, creates and pushes the new annotated Git tag, cross-compiles static binaries with the embedded version (`testo version`) for Linux (`amd64`/`arm64`), macOS (`amd64`/`arm64`), and Windows (`amd64`), generates `checksums.txt`, and publishes a GitHub Release with auto-generated notes.

---

## Troubleshooting

- **`no Go files in .` when running `go run .`**
  The entrypoint is inside `cmd/testo`. Use `go run ./cmd/testo <command>` or build with `go build -o bin/testo ./cmd/testo`.
- **`go.sum` checksum mismatch / missing module entry**
  Run `go mod tidy` from the project root to refresh dependencies and checksums.
- **`connect to Ollama at http://localhost:11434` error**
  Ensure Ollama is running (`ollama serve`) and verify with `./bin/testo check`.
- **`configured model "<name>" not found locally`**
  Pull the model configured in `testo.yaml` (e.g. `ollama pull gemma4`) or pass `--model <installed-model>`.
- **`connect to lightpanda at ws://127.0.0.1:9222` error**
  Install Lightpanda (`brew install lightpanda-io/browser/lightpanda`), set `browser.executable_path`, start it manually, or switch to `--browser chromium`.
- **Site relies on complex rendering or needs failure screenshots**
  Run with `--browser chromium` (or `chrome-headless-shell`) and set `browser.screenshot_dir: "screenshots"` in `testo.yaml`.

---

## License

Apache License 2.0 — see [LICENSE](LICENSE).

*(Note: Lightpanda is licensed separately under AGPL-3.0; Testo does not bundle the Lightpanda binary and only connects to it over CDP when installed separately.)*
