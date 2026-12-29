package browser

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/launcher/flags"
	"github.com/go-rod/rod/lib/proto"

	"testo/internal/config"
)

const defaultLightweightCDPURL = "ws://127.0.0.1:9222"

// ErrScreenshotsUnsupported is returned when screenshots are requested on a layoutless browser.
var ErrScreenshotsUnsupported = errors.New("screenshots are not supported by layoutless browser engines")

type Controller struct {
	browser     *rod.Browser
	cmd         *exec.Cmd
	engine      string
	layoutless  bool
	stepTimeout time.Duration
	width       int
	height      int
}

type ElementInfo struct {
	ID          int    `json:"id"`
	Tag         string `json:"tag"`
	Type        string `json:"type,omitempty"`
	Role        string `json:"role,omitempty"`
	Text        string `json:"text,omitempty"`
	Name        string `json:"name,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Href        string `json:"href,omitempty"`
	Value       string `json:"value,omitempty"`
}

type Snapshot struct {
	URL         string        `json:"url"`
	Title       string        `json:"title"`
	Elements    []ElementInfo `json:"elements"`
	VisibleText string        `json:"visible_text"`
}

func (s Snapshot) FormatPrompt() string {
	var b strings.Builder
	fmt.Fprintf(&b, "URL: %s\n", s.URL)
	fmt.Fprintf(&b, "Title: %s\n\n", s.Title)
	b.WriteString("Interactive Elements:\n")
	if len(s.Elements) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, el := range s.Elements {
			fmt.Fprintf(&b, "[%d] <%s", el.ID, el.Tag)
			if el.Type != "" {
				fmt.Fprintf(&b, " type=%q", el.Type)
			}
			if el.Role != "" {
				fmt.Fprintf(&b, " role=%q", el.Role)
			}
			if el.Name != "" {
				fmt.Fprintf(&b, " name=%q", el.Name)
			}
			if el.Placeholder != "" {
				fmt.Fprintf(&b, " placeholder=%q", el.Placeholder)
			}
			if el.Value != "" {
				fmt.Fprintf(&b, " value=%q", el.Value)
			}
			if el.Href != "" {
				fmt.Fprintf(&b, " href=%q", el.Href)
			}
			b.WriteString(">")
			if el.Text != "" {
				fmt.Fprintf(&b, " %s", el.Text)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\nVisible Page Text:\n")
	if s.VisibleText == "" {
		b.WriteString("(empty)\n")
	} else {
		b.WriteString(s.VisibleText)
		b.WriteString("\n")
	}
	return b.String()
}

func New(cfg config.BrowserConfig) (*Controller, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	engine := cfg.NormalizedEngine()
	layoutless := cfg.IsLayoutless()

	var (
		controlURL string
		cmd        *exec.Cmd
		err        error
	)

	switch {
	case strings.TrimSpace(cfg.CDPURL) != "":
		controlURL, err = resolveCDPURL(cfg.CDPURL)
	case engine == config.EngineChromium:
		controlURL, err = launchChromium(cfg, cfg.Headless, "")
	case engine == config.EngineChromeHeadlessShell:
		binPath := cfg.ExecutablePath
		if binPath == "" {
			if found, lookErr := exec.LookPath("chrome-headless-shell"); lookErr == nil {
				binPath = found
			} else {
				return nil, fmt.Errorf("chrome-headless-shell not found in PATH; install it or set browser.executable_path in testo.yaml")
			}
		}
		controlURL, err = launchChromium(cfg, true, binPath)
	case engine == config.EngineLightpanda:
		controlURL, cmd, err = startOrConnectLightpanda(cfg)
	case engine == config.EngineObscura, engine == config.EngineMoli:
		controlURL, err = resolveCDPURL(defaultLightweightCDPURL)
	default:
		return nil, fmt.Errorf("unsupported browser engine %q", engine)
	}
	if err != nil {
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		return nil, err
	}

	b := rod.New().ControlURL(controlURL)
	if err := b.Connect(); err != nil {
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		if (engine == config.EngineLightpanda || engine == config.EngineObscura || engine == config.EngineMoli) && cfg.CDPURL == "" {
			return nil, fmt.Errorf("connect to %s at %s (start the browser server or set browser.cdp_url in testo.yaml): %w", engine, controlURL, err)
		}
		return nil, fmt.Errorf("connect to browser (%s) at %s: %w", engine, controlURL, err)
	}

	return &Controller{
		browser:     b,
		cmd:         cmd,
		engine:      engine,
		layoutless:  layoutless,
		stepTimeout: time.Duration(cfg.StepTimeoutSeconds) * time.Second,
		width:       cfg.ViewportWidth,
		height:      cfg.ViewportHeight,
	}, nil
}

func (c *Controller) Engine() string     { return c.engine }
func (c *Controller) IsLayoutless() bool { return c.layoutless }

func launchChromium(cfg config.BrowserConfig, headless bool, binPath string) (string, error) {
	l := launcher.New().Headless(headless)
	if binPath != "" {
		l = l.Bin(binPath)
	} else if cfg.ExecutablePath != "" {
		l = l.Bin(cfg.ExecutablePath)
	}

	for _, rawArg := range cfg.Args {
		arg := strings.TrimSpace(rawArg)
		if arg == "" {
			continue
		}
		arg = strings.TrimPrefix(arg, "--")
		if k, v, hasVal := strings.Cut(arg, "="); hasVal {
			l = l.Set(flags.Flag(k), v)
		} else {
			l = l.Set(flags.Flag(arg))
		}
	}

	controlURL, err := l.Launch()
	if err != nil {
		return "", fmt.Errorf("launch browser: %w", err)
	}
	return controlURL, nil
}

func resolveCDPURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if strings.HasPrefix(u, "ws://") || strings.HasPrefix(u, "wss://") {
		return u, nil
	}
	resolved, err := launcher.ResolveURL(u)
	if err != nil {
		return "", fmt.Errorf("resolve CDP URL %q: %w", u, err)
	}
	return resolved, nil
}

func startOrConnectLightpanda(cfg config.BrowserConfig) (string, *exec.Cmd, error) {
	binPath := strings.TrimSpace(cfg.ExecutablePath)
	if binPath == "" {
		if found, err := exec.LookPath("lightpanda"); err == nil {
			binPath = found
		}
	}
	if binPath == "" {
		// Fall back to a locally running Lightpanda CDP server if already started.
		return defaultLightweightCDPURL, nil, nil
	}

	port, err := freePort()
	if err != nil {
		return "", nil, fmt.Errorf("allocate port for lightpanda: %w", err)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	args := []string{"serve", "--host", "127.0.0.1", "--port", fmt.Sprintf("%d", port)}
	args = append(args, cfg.Args...)

	cmd := exec.Command(binPath, args...)
	if err := cmd.Start(); err != nil {
		return "", nil, fmt.Errorf("start lightpanda (%s): %w", binPath, err)
	}

	if err := waitForTCP(addr, 5*time.Second); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return "", nil, fmt.Errorf("wait for lightpanda CDP server on %s: %w", addr, err)
	}

	return "ws://" + addr, cmd, nil
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func waitForTCP(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 150*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("timed out after %s", timeout)
}

func (c *Controller) Close() error {
	var closeErr error
	if c.browser != nil {
		closeErr = c.browser.Close()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	}
	return closeErr
}

func (c *Controller) NewPage() (*rod.Page, error) {
	return c.newPageOn(c.browser)
}

// NewIsolatedPage opens a fresh page inside an isolated incognito browser context
// when supported (so cookies and localStorage never bleed across tests/groups).
// On lightweight engines that do not support incognito contexts, it falls back
// to a fresh page on the main browser connection.
func (c *Controller) NewIsolatedPage() (*rod.Page, func(), error) {
	if !c.layoutless {
		if inc, err := c.browser.Incognito(); err == nil {
			page, err := c.newPageOn(inc)
			if err != nil {
				_ = inc.Close()
				return nil, nil, err
			}
			cleanup := func() {
				_ = page.Close()
				_ = inc.Close()
			}
			return page, cleanup, nil
		}
	}
	page, err := c.newPageOn(c.browser)
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() {
		_ = page.Close()
	}
	return page, cleanup, nil
}

func (c *Controller) newPageOn(b *rod.Browser) (*rod.Page, error) {
	page, err := b.Page(proto.TargetCreateTarget{})
	if err != nil {
		return nil, fmt.Errorf("create page: %w", err)
	}
	err = page.SetViewport(&proto.EmulationSetDeviceMetricsOverride{
		Width:             c.width,
		Height:            c.height,
		DeviceScaleFactor: 1,
	})
	if err != nil && !c.layoutless {
		_ = page.Close()
		return nil, fmt.Errorf("set viewport: %w", err)
	}
	return page, nil
}

func (c *Controller) Navigate(page *rod.Page, url string) error {
	p := page.Timeout(c.stepTimeout)
	if err := p.Navigate(url); err != nil {
		return fmt.Errorf("navigate to %q: %w", url, err)
	}
	_ = p.WaitLoad()
	return nil
}

func (c *Controller) Snapshot(page *rod.Page) (Snapshot, error) {
	p := page.Timeout(c.stepTimeout)
	res, err := p.Eval(`(layoutless) => {
		const isVisible = (el) => {
			if (el.hidden || el.getAttribute('aria-hidden') === 'true') return false;
			const style = window.getComputedStyle ? window.getComputedStyle(el) : null;
			if (style && (style.visibility === 'hidden' || style.display === 'none')) return false;
			if (layoutless) return true;
			const rect = el.getBoundingClientRect ? el.getBoundingClientRect() : null;
			return rect ? (rect.width > 0 && rect.height > 0) : true;
		};

		document.querySelectorAll('[data-testo-id]').forEach(el => el.removeAttribute('data-testo-id'));

		const selector = 'a, button, input, textarea, select, [role="button"], [role="link"]';
		const nodes = Array.from(document.querySelectorAll(selector));
		const elements = [];
		let id = 1;
		for (const el of nodes) {
			if (!isVisible(el)) continue;
			if (id > 100) break;
			el.setAttribute('data-testo-id', String(id));
			const rawText = el.innerText || el.textContent || el.getAttribute('aria-label') || el.getAttribute('title') || '';
			const text = String(rawText).trim().replace(/\s+/g, ' ').slice(0, 120);
			const tag = el.tagName.toLowerCase();
			elements.push({
				id,
				tag,
				type: el.getAttribute('type') || '',
				role: el.getAttribute('role') || '',
				text,
				name: el.getAttribute('name') || '',
				placeholder: el.getAttribute('placeholder') || '',
				href: tag === 'a' ? (el.getAttribute('href') || '').slice(0, 150) : '',
				value: (tag === 'input' || tag === 'textarea') ? String(el.value || '').slice(0, 80) : ''
			});
			id++;
		}

		const bodyText = document.body ? (document.body.innerText || document.body.textContent || '') : '';
		const visibleText = String(bodyText).trim().replace(/\n{3,}/g, '\n\n').slice(0, 4000);
		return JSON.stringify({
			url: location.href,
			title: document.title,
			elements,
			visible_text: visibleText
		});
	}`, c.layoutless)
	if err != nil {
		return Snapshot{}, fmt.Errorf("snapshot page: %w", err)
	}

	var snap Snapshot
	if err := json.Unmarshal([]byte(res.Value.Str()), &snap); err != nil {
		return Snapshot{}, fmt.Errorf("decode snapshot: %w", err)
	}
	return snap, nil
}

func (c *Controller) findElement(page *rod.Page, targetID int, selector string) (*rod.Element, error) {
	p := page.Timeout(c.stepTimeout)
	if targetID > 0 {
		sel := fmt.Sprintf(`[data-testo-id="%d"]`, targetID)
		el, err := p.Element(sel)
		if err != nil {
			return nil, fmt.Errorf("find element target_id=%d: %w", targetID, err)
		}
		return el, nil
	}
	if selector != "" {
		el, err := p.Element(selector)
		if err != nil {
			return nil, fmt.Errorf("find element %q: %w", selector, err)
		}
		return el, nil
	}
	return nil, fmt.Errorf("action requires target_id or selector")
}

func (c *Controller) Click(page *rod.Page, targetID int, selector string) error {
	el, err := c.findElement(page, targetID, selector)
	if err != nil {
		return err
	}
	if !c.layoutless {
		_ = el.ScrollIntoView()
		if err := el.Click(proto.InputMouseButtonLeft, 1); err != nil {
			return fmt.Errorf("click element: %w", err)
		}
	} else {
		if _, err := el.Eval(`() => { this.click(); }`); err != nil {
			return fmt.Errorf("click element (layoutless): %w", err)
		}
	}
	_ = page.Timeout(c.stepTimeout).WaitLoad()
	return nil
}

func (c *Controller) Type(page *rod.Page, targetID int, selector string, text string) error {
	el, err := c.findElement(page, targetID, selector)
	if err != nil {
		return err
	}
	if !c.layoutless {
		_ = el.ScrollIntoView()
		_ = el.SelectAllText()
		if err := el.Input(text); err != nil {
			return fmt.Errorf("type into element: %w", err)
		}
		return nil
	}
	_, err = el.Eval(`(val) => {
		this.focus && this.focus();
		this.value = val;
		this.dispatchEvent(new Event('input', { bubbles: true }));
		this.dispatchEvent(new Event('change', { bubbles: true }));
	}`, text)
	if err != nil {
		return fmt.Errorf("type into element (layoutless): %w", err)
	}
	return nil
}

func (c *Controller) Press(page *rod.Page, keyName string) error {
	var key input.Key
	switch strings.ToLower(strings.TrimSpace(keyName)) {
	case "enter", "return":
		key = input.Enter
	case "tab":
		key = input.Tab
	case "escape", "esc":
		key = input.Escape
	case "backspace":
		key = input.Backspace
	default:
		return fmt.Errorf("unsupported key %q (supported: enter, tab, escape, backspace)", keyName)
	}
	if err := page.Keyboard.Press(key); err != nil {
		return fmt.Errorf("press key %q: %w", keyName, err)
	}
	_ = page.Timeout(c.stepTimeout).WaitLoad()
	return nil
}

func (c *Controller) Screenshot(page *rod.Page, path string) error {
	if c.layoutless {
		return ErrScreenshotsUnsupported
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create screenshot dir: %w", err)
	}
	data, err := page.Screenshot(true, nil)
	if err != nil {
		return fmt.Errorf("capture screenshot: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write screenshot %q: %w", path, err)
	}
	return nil
}
