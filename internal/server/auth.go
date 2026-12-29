package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const (
	sessionCookieName = "testo_session"
	sessionTTL        = 24 * time.Hour
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) authEnabled() bool {
	return s.cfg.Server.Auth.Enabled
}

func (s *Server) validCredentials(user, pass string) bool {
	wantUser := strings.TrimSpace(s.cfg.Server.Auth.Username)
	wantPass := s.cfg.Server.Auth.Password
	userOK := subtle.ConstantTimeCompare([]byte(user), []byte(wantUser)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(pass), []byte(wantPass)) == 1
	return userOK && passOK
}

func (s *Server) newSession() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	now := time.Now()
	s.mu.Lock()
	if s.sessions == nil {
		s.sessions = make(map[string]time.Time)
	}
	for k, exp := range s.sessions {
		if now.After(exp) {
			delete(s.sessions, k)
		}
	}
	s.sessions[token] = now.Add(sessionTTL)
	s.mu.Unlock()
	return token, nil
}

func (s *Server) isAuthenticated(r *http.Request) bool {
	if !s.authEnabled() {
		return true
	}

	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" {
		now := time.Now()
		s.mu.Lock()
		exp, ok := s.sessions[cookie.Value]
		if ok && now.After(exp) {
			delete(s.sessions, cookie.Value)
			ok = false
		}
		s.mu.Unlock()
		if ok {
			return true
		}
	}

	if user, pass, ok := r.BasicAuth(); ok {
		return s.validCredentials(user, pass)
	}

	return false
}

func (s *Server) requireAuth(next http.HandlerFunc, isAPI bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.isAuthenticated(r) {
			next(w, r)
			return
		}
		if isAPI {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}
		http.Redirect(w, r, "/login", http.StatusFound)
	}
}

func (s *Server) requireAuthHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isAuthenticated(r) {
			next.ServeHTTP(w, r)
			return
		}
		http.Redirect(w, r, "/login", http.StatusFound)
	})
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authEnabled() || s.isAuthenticated(r) {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(loginHTML))
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authEnabled() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "auth_enabled": false})
		return
	}

	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if !s.validCredentials(strings.TrimSpace(req.Username), req.Password) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid username or password"})
		return
	}

	token, err := s.newSession()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create session"})
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" {
		s.mu.Lock()
		delete(s.sessions, cookie.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

const loginHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Testo — Sign In</title>
  <style>
    :root {
      --bg: #0f172a;
      --surface: #1e293b;
      --surface-2: #0b1220;
      --border: #334155;
      --text: #f1f5f9;
      --muted: #94a3b8;
      --fail: #ef4444;
      --fail-soft: rgba(239, 68, 68, 0.14);
      --accent: #38bdf8;
    }
    * { box-sizing: border-box; }
    body {
      margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      background: var(--bg); color: var(--text); padding: 20px;
    }
    .card {
      width: 100%; max-width: 380px; background: var(--surface); border: 1px solid var(--border);
      border-radius: 14px; padding: 28px 26px;
    }
    h1 { margin: 0 0 6px; font-size: 1.5rem; }
    p { margin: 0 0 20px; color: var(--muted); font-size: 0.9rem; }
    label { display: block; font-size: 0.82rem; color: var(--muted); margin-bottom: 6px; }
    input {
      width: 100%; padding: 10px 12px; margin-bottom: 14px; border-radius: 8px;
      border: 1px solid var(--border); background: var(--surface-2); color: var(--text);
      font-size: 0.95rem;
    }
    button {
      width: 100%; padding: 10px 14px; border-radius: 8px; border: none;
      background: var(--accent); color: #082f49; font-weight: 700; font-size: 0.95rem;
      cursor: pointer; margin-top: 4px;
    }
    button:disabled { opacity: 0.6; cursor: not-allowed; }
    .err {
      display: none; margin-bottom: 14px; padding: 9px 12px; border-radius: 8px;
      background: var(--fail-soft); color: var(--fail); font-size: 0.86rem;
    }
  </style>
</head>
<body>
  <form class="card" id="login-form">
    <h1>Testo</h1>
    <p>Sign in to access the test dashboard.</p>
    <div class="err" id="err-box"></div>
    <label for="username">Username</label>
    <input id="username" name="username" autocomplete="username" required autofocus />
    <label for="password">Password</label>
    <input id="password" name="password" type="password" autocomplete="current-password" required />
    <button type="submit" id="submit-btn">Sign In</button>
  </form>
  <script>
    const form = document.getElementById('login-form');
    const errBox = document.getElementById('err-box');
    const btn = document.getElementById('submit-btn');
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      errBox.style.display = 'none';
      btn.disabled = true;
      try {
        const res = await fetch('/api/login', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            username: document.getElementById('username').value,
            password: document.getElementById('password').value
          })
        });
        if (!res.ok) {
          const data = await res.json().catch(() => ({}));
          errBox.textContent = data.error || 'Sign in failed';
          errBox.style.display = 'block';
          btn.disabled = false;
          return;
        }
        window.location.href = '/';
      } catch (err) {
        errBox.textContent = 'Could not reach server';
        errBox.style.display = 'block';
        btn.disabled = false;
      }
    });
  </script>
</body>
</html>
`
