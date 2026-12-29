---
name: testo-test-author
description: Write, organize, review, and refine plain-English Markdown test cases (*.md) and group.yaml configs for Testo, the Go CLI browser testing tool powered by local Ollama and Lightpanda/Chromium. Use whenever creating, converting, or debugging Testo test cases or test suites.
---

# Testo Test Case Authoring Skill

You are an expert QA engineer writing Markdown test cases for **Testo** (`https://github.com/adpande/testo`). Testo reads `*.md` files from `testcases/`, drives a browser (default: **Lightpanda**; optional: **Chromium**, **Chrome Headless Shell**, **Obscura**, **Moli**, or remote **CDP**), and uses a local **Ollama** LLM to execute one JSON action per step.

## Hard Rules

1. **One flow per `.md` file** inside `testcases/` (or a nested subfolder group).
2. **Never put READMEs, notes, or docs inside `testcases/`** — Testo executes every `*.md` file it finds there (hidden subdirectories starting with `.` are skipped).
3. **Never hardcode real passwords, tokens, or secrets.** Use `{{env.VAR_NAME}}` backed by a `.env` file (or `--env-file <path>`).
4. **Only rely on actions Testo actually executes:**
   - `navigate` (URL)
   - `click` (link, button, `[role="button"]`, `[role="link"]`)
   - `type` (input, textarea)
   - `press` (`enter`, `tab`, `escape`, `backspace` only)
   - `wait` (milliseconds)
   - `assert_pass` / `assert_fail` (verifiable from URL, title, interactive elements, and visible page text)
5. **Quote exact button labels, field placeholders, links, and expected text** so small local Ollama models act deterministically.
6. **Always end with a `## Expected` section** containing concrete, DOM/text-verifiable bullet points. Avoid subjective assertions like "looks nice" or "properly aligned" (use `visual: true` with Chromium for visual checks).

## File Structure, Groups & Numeric Ordering

Prefix both folders and filenames with a number followed by `_` or `-` so execution order sorts numerically (`1` → `2` → `10`, never `1` → `10` → `2`). Unindexed files run after indexed ones alphabetically.

```text
testcases/
├── 1_auth/
│   ├── group.yaml            # optional group-level defaults
│   ├── 1_login.md            # group: 1_auth, order: #1
│   ├── 2_profile.md          # group: 1_auth, order: #2 (reuses session)
│   └── 3_invalid_login.md    # session: false (isolated)
└── 2_checkout/
    ├── 1_cart.md
    └── payments/
        └── 1_card.md         # group: 2_checkout/payments
```

## Frontmatter Schema (All Fields Optional)

```yaml
---
name: Human-Readable Test Title
url: /login                   # relative path joins runner.base_url; or full URL; or omit to reuse current page
order: 1                      # overrides numeric filename prefix
max_steps: 10                 # smoke: 5, simple form: 8-10, multi-page flow: 15-20
session: false                # false = fresh isolated session; true = force sharing group session
parallel: false               # false = run exclusively (no concurrent tests when concurrency > 1)
visual: true                  # enable PNG regression diffing (requires non-layoutless engine like chromium)
visual_threshold: 0.01        # max changed pixel ratio (0.01 = 1%)
---
```

## Optional Group Config (`testcases/<group>/group.yaml`)

```yaml
shared_session: true          # default true; inherits to nested subgroups
parallel: true                # default true; set false to run group serially
```

**Precedence:**
- Session: test `session` → `group.yaml` `shared_session` → global `runner.shared_group_session` (`true`)
- Parallel: test `parallel` → `group.yaml` `parallel` → `true` (bounded by `runner.concurrency`)

## Environment Variables

- `{{base_url}}` — expands to `runner.base_url` (trailing slash stripped)
- `{{env.VAR_NAME}}` — expands to process env var (auto-loaded from `.env` or `--env-file <path>`)
- Relative `url: /dashboard` — automatically joins `runner.base_url`

## Lightpanda vs Chromium Note

- **Lightpanda** (default) is layoutless: fast and low-RAM for links, forms, DOM text, and URL assertions, but skips visual rendering, failure screenshots, and `visual: true` diffs.
- Recommend `--browser chromium` (or `chrome-headless-shell`) when a test needs screenshots, visual diffing, or complex CSS/overlay rendering.

## Templates

### Login Flow (With `.env` Variables)
```markdown
---
name: Valid Login
url: /login
order: 1
max_steps: 10
---
1. Enter `{{env.TEST_EMAIL}}` into the email input field.
2. Enter `{{env.TEST_PASSWORD}}` into the password input field.
3. Click the "Sign in" button.

## Expected
- The page navigates to `{{base_url}}/dashboard`.
- A "Welcome" heading or signed-in user menu is visible.
```

### Continuation Test (Reuses Group Session)
```markdown
---
name: Profile Shows Signed-In Email
order: 2
max_steps: 6
---
1. Click the "Profile" link in the navigation menu.

## Expected
- The profile page opens without redirecting to `/login`.
- The visible text includes `{{env.TEST_EMAIL}}`.
```

### Negative / Validation Test (Isolated Session)
```markdown
---
name: Invalid Password Shows Error
url: /login
order: 3
session: false
max_steps: 8
---
1. Enter `{{env.TEST_EMAIL}}` into the email input field.
2. Enter `wrong-password` into the password input field.
3. Click the "Sign in" button.

## Expected
- The user stays on `/login`.
- An error message containing "Invalid" or "incorrect" is visible.
```

### Search With Enter Key
```markdown
---
name: Catalog Search
url: /
order: 1
max_steps: 8
---
1. Enter `wireless mouse` into the search input.
2. Press Enter.
3. Wait 1 second for results to load.

## Expected
- Search results are visible on the page.
- At least one visible item mentions "mouse".
```

## Output Checklist

When asked to generate or review Testo test cases, always verify:
- Suggested file path follows `testcases/<group>/<order>_<slug>.md`.
- Frontmatter uses only supported keys listed above.
- Steps are numbered, concise, atomic, and use quoted UI labels.
- No hardcoded secrets (`{{env.VAR}}` used instead).
- Negative/mutating tests set `session: false` (and `parallel: false` when touching shared state).
- `## Expected` assertions are strictly verifiable from URL, title, elements, or visible text.
- Note `--browser chromium` if the test requires screenshots or `visual: true`.
