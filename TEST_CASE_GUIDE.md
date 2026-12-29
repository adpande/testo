# Testo Test Case Guide

This guide explains how to write, organize, order, and run Markdown test cases in **Testo** so local Ollama models execute them reliably.

> **AI Authoring Skill:** Install [skills/testo-test-author/SKILL.md](skills/testo-test-author/SKILL.md) in **Claude**, **ChatGPT**, **Claude Code**, or **Antigravity** to generate and review valid Testo test cases automatically.

> **Important:** Testo treats every `*.md` file inside `testcases/` as an executable test case. Keep documentation files (like this guide) outside `testcases/`.

---

## 1. Anatomy of a Test Case

Every test case is a single `.md` file with **optional YAML frontmatter** followed by plain-English instructions and clear expected outcomes:

```markdown
---
name: Valid Login
url: https://your-app.local/login
order: 1
max_steps: 10
---
1. Enter `demo@example.com` into the email field.
2. Enter `secret123` into the password field.
3. Click the "Sign in" button.

## Expected
- The page navigates to the dashboard.
- A "Welcome" heading or user menu is visible.
```

Frontmatter is completely optional. If you omit it, Testo treats the whole file as instructions, derives the test name from the filename, and uses `runner.base_url` and `runner.max_steps` from `testo.yaml`.

### Frontmatter Reference

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | No | Display name shown in CLI output, reports, and dashboard. Defaults to the filename without `.md` (and without any leading numeric prefix like `1_`). |
| `url` | string | No | Starting URL opened before step 1. Falls back to `runner.base_url` in `testo.yaml`. |
| `order` | integer | No | Explicit numeric execution index; overrides a filename prefix such as `1_`. |
| `max_steps` | integer | No | Step limit for this test case only. Falls back to `runner.max_steps` (default `15`). |
| `session` | boolean | No | Set `false` to run this test in a fresh isolated browser session instead of sharing the group's session, or `true` to force sharing. |
| `parallel` | boolean | No | Set `false` to run this test exclusively (never concurrently with other tests when `runner.concurrency > 1`). |

### Group Browser Sessions & Parallelism (`group.yaml`)

By default (`runner.shared_group_session: true`), tests inside the same group share **one browser session** (cookies, `localStorage`, and current page) so `2_profile.md` stays logged in after `1_login.md`, while switching groups starts a fresh isolated context (via incognito context on Chromium).

To disable shared sessions or parallel execution for a specific group (and its nested subgroups), add a `group.yaml` file inside that folder:

```yaml
# testcases/2_isolated/group.yaml
shared_session: false
parallel: false
```

Or control globally in `testo.yaml` (`runner.shared_group_session`, `runner.concurrency`) or per run with `--shared-session=false` / `--concurrency <n>`.

**Precedence:** test case frontmatter (`session` / `parallel`) → folder `group.yaml` (`shared_session` / `parallel`) → global `runner.*`.

---

## 2. Grouping & Execution Order

Organize test cases into folders (and nested subfolders) inside `testcases/`. Prefix filenames and folder names with a number followed by `_` or `-` (for example `1_`, `2_`, `10_`) to control execution order numerically:

```text
testcases/
├── example.md                    # group: (root)
├── 1_auth/
│   ├── 1_login.md                # group: 1_auth, order: #1
│   ├── 2_invalid_login.md        # group: 1_auth, order: #2
│   └── 10_logout.md              # group: 1_auth, order: #10
└── 2_checkout/
    ├── 1_add_to_cart.md          # group: 2_checkout, order: #1
    └── payments/
        └── 1_card_payment.md     # group: 2_checkout/payments, order: #1
```

**Ordering rules:**
- Numeric prefixes sort numerically (`1` → `2` → `10`, not `1` → `10` → `2`).
- Both folder segments (`1_auth`, `2_checkout`, `10_reports`) and filenames (`1_login.md`, `2_profile.md`, `10_logout.md`) support numeric prefixes.
- Unindexed files/folders run after indexed ones in alphabetical order.
- Hidden subdirectories (names starting with `.`) are skipped.
- Test IDs use the relative path (e.g. `1_auth/1_login`), so two different groups can safely share filenames like `1_smoke.md`.

---

## 3. Supported Browser Actions

When writing steps, describe actions that map cleanly to Testo's browser actions:

| Action | Good Way to Phrase It |
|---|---|
| `navigate` | `Open https://example.com/pricing.` |
| `click` | `Click the "Sign in" button.` / `Click the "Learn more" link.` |
| `type` | `Enter "demo@example.com" into the "Email" input.` |
| `press` | `Press Enter.` *(Supported keys: `enter`, `tab`, `escape`, `backspace`.)* |
| `wait` | `Wait 1 second for the search results to load.` |
| `assert_pass` / `assert_fail` | Listed clearly under `## Expected`. |

---

## 4. Examples

### A. Simple Smoke Test

```markdown
---
name: Example Domain Smoke Test
url: https://example.com
order: 1
max_steps: 5
---
1. Open the page at `https://example.com`.
2. Read the main heading and body content.
3. Confirm there is a link to learn more information.

## Expected
- The page title or main heading contains "Example Domain".
- The page includes a visible link for more information (e.g. "Learn more" or "More information...").
```

### B. Negative / Validation Test (Isolated Session)

Use `session: false` when a negative test should run in a fresh isolated browser session without affecting the rest of the group:

```markdown
---
name: Invalid Password Shows Error
url: https://your-app.local/login
order: 2
session: false
max_steps: 8
---
1. Enter `demo@example.com` into the email field.
2. Enter `wrong-password` into the password field.
3. Click the "Sign in" button.

## Expected
- The user remains on the login page.
- An error message like "Invalid email or password" is visible.
```

### C. Search Flow Using `Enter`

```markdown
---
name: Catalog Search
url: https://your-app.local/
order: 1
max_steps: 8
---
1. Type `wireless mouse` into the search box.
2. Press Enter to submit the search.
3. Wait for results to appear.

## Expected
- Search results are displayed on the page.
- At least one visible item mentions "mouse".
```

### D. Shared Base URL (No `url` in Frontmatter)

If `runner.base_url: "https://your-app.local"` is set in `testo.yaml`, individual test cases can omit `url`:

```markdown
---
name: Pricing Page Loads
order: 3
---
1. Click the "Pricing" link in the navigation bar.

## Expected
- The URL or heading shows the Pricing page.
- Monthly and Annual plans are visible.
```

### E. Continuation Step Reusing Group Session

When `testcases/1_auth/1_login.md` logs in and lands on the dashboard, `2_profile.md` in the same folder can omit `url` and continue directly in the shared session:

```markdown
---
name: Profile Page Shows Signed-In User
order: 2
max_steps: 6
---
1. Click the "Profile" link in the navigation menu.

## Expected
- The user's profile page opens without redirecting to login.
- The signed-in email `demo@example.com` is visible.
```

### F. Using Environment Variables (`.env`)

Keep URLs and credentials out of committed `.md` files by loading them from `.env` (auto-loaded) or `--env-file <path>`:

```env
# .env
APP_URL=https://staging.example.com
TEST_EMAIL=qa@example.com
TEST_PASSWORD=secret
```

```markdown
---
name: Login With Env Vars
url: /login
order: 1
---
1. Enter `{{env.TEST_EMAIL}}` into the email field.
2. Enter `{{env.TEST_PASSWORD}}` into the password field.
3. Click the "Sign in" button.

## Expected
- Navigates to `{{base_url}}/dashboard`.
```

When `runner.base_url: "${APP_URL}"` is set in `testo.yaml`, relative URLs like `url: /login` automatically resolve against it.

---

## 5. Best Practices for Local Ollama Models

Smaller local models perform dramatically better with concise, unambiguous instructions:

1. **Quote exact labels and text.** Write `Click the "Create Account" button` instead of `Create an account`.
2. **Use one clear user flow per `.md` file.** Split large end-to-end journeys into ordered files (`1_signup.md`, `2_create_project.md`, `3_delete_project.md`).
3. **Make `## Expected` verifiable from page text/DOM.** Local models inspect the page URL, title, interactive elements, and visible text—not pixel styling.
   - Good: `The heading contains "Order Confirmed" and an order number is shown.`
   - Weak: `The confirmation card looks nicely aligned.`
4. **Set realistic `max_steps`.** Give smoke tests `5`, simple forms `8–10`, and multi-page flows `15–20`.
5. **Keep test data explicit.** Put exact usernames, emails, search terms, and values directly in the steps (avoid secret production passwords in committed test files).

---

## 6. Lightpanda (Default) vs. Chromium

Testo defaults to **Lightpanda**, which runs in layoutless mode for speed and low memory usage. It handles DOM navigation, links, forms, and text assertions well, but skips visual rendering and screenshots.

Switch to Chromium for a run when a test requires:
- Full CSS/layout rendering or heavy client-side overlays
- Visual browser debugging (`--headless=false`)
- Failure screenshots (`browser.screenshot_dir` in `testo.yaml`)

```bash
./bin/testo run testcases/1_auth/1_login.md --browser chromium --verbose
```

---

## 7. Running, Inspecting & Debugging Test Cases

```bash
# List all discovered test cases with groups and execution order
./bin/testo list

# Run all test cases (saves timestamped report archive under reports/runs/<timestamp>/)
./bin/testo run --verbose

# Run one group (includes nested subgroups)
./bin/testo run --group 1_auth --verbose

# Run a single file
./bin/testo run testcases/example.md --verbose

# Force fresh isolated session for every test in this run
./bin/testo run --shared-session=false --verbose

# Launch the web dashboard to multi-select tests with checkboxes,
# inspect per-test pass/fail history, and browse saved reports
./bin/testo serve
```

> **Note:** Every run permanently saves a timestamped archive under `reports/runs/<YYYYMMDD-HHMMSS.mmm>/` (`report.html` and `report.json`) and updates `reports/history.json`. If `notifications.google_chat.webhook_url` is configured, failed tests also send alerts to Google Chat automatically.

**Debugging tip:** Always pass `--verbose` in the CLI (or inspect the **Run Results** tab in `testo serve`) to see each step's LLM `thought`, `action`, `target_id`, and any element error.
