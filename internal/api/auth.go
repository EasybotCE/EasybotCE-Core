package api

import (
	"errors"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"easybot/internal/application"
)

func canonicalOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.HasSuffix(u.Host, ":") {
		return ""
	}
	port := u.Port()
	switch u.Scheme {
	case "http":
		if port == "" {
			port = "80"
		}
	case "https":
		if port == "" {
			port = "443"
		}
	default:
		return ""
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return ""
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), strconv.Itoa(int(n)))
}

func validWriteOrigin(r *http.Request, publicOrigin string) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	if publicOrigin == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		publicOrigin = scheme + "://" + r.Host
	}
	want := canonicalOrigin(publicOrigin)
	return want != "" && canonicalOrigin(origins[0]) == want
}

func validWriteType(r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	if len(r.Header.Values("Content-Type")) != 1 {
		return false
	}
	typ, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}
	parts := strings.Split(r.URL.Path, "/")
	upload := r.Method == http.MethodPost && (r.URL.Path == "/api/v1/plugins/import" || r.URL.Path == "/api/v1/templates/import" || (len(parts) == 6 && strings.HasPrefix(r.URL.Path, "/api/v1/templates/") && parts[4] != "" && parts[5] == "draft") || (len(parts) == 7 && strings.HasPrefix(r.URL.Path, "/api/v1/managed-servers/") && parts[5] == "modules" && (parts[6] == "plugins" || parts[6] == "mods")) || (len(parts) == 6 && strings.HasPrefix(r.URL.Path, "/api/v1/adapter/") && parts[4] != "" && (parts[5] == "media-file" || parts[5] == "markdown-image")))
	if upload {
		return typ == "multipart/form-data" && params["boundary"] != ""
	}
	return typ == "application/json"
}

func (s *server) security(next http.Handler) http.Handler {
	publicOrigin := strings.TrimSpace(os.Getenv("EASYBOT_PUBLIC_ORIGIN"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
				if !validWriteOrigin(r, publicOrigin) {
					writeJSON(w, http.StatusForbidden, map[string]string{"message": "cross-origin write rejected: check Host and EASYBOT_PUBLIC_ORIGIN"})
					return
				}
				if !validWriteType(r) {
					writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"message": "use application/json, or multipart/form-data for ZIP uploads"})
					return
				}
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/") && r.Method != http.MethodOptions {
			switch r.URL.Path {
			case "/api/v1/health", "/api/v1/setup/status", "/api/v1/auth/session", "/api/v1/auth/login":
			default:
				cookie, err := r.Cookie(sessionCookie)
				if err != nil {
					writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "authentication required"})
					return
				}
				if ok, err := s.auth.Authenticated(r.Context(), cookie.Value); err != nil || !ok {
					writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "authentication required"})
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) setupStatus(w http.ResponseWriter, r *http.Request) {
	complete, err := s.auth.SetupComplete(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "setup status unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"initialized": complete})
}

func (s *server) authSession(w http.ResponseWriter, r *http.Request) {
	authenticated := false
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		authenticated, _ = s.auth.Authenticated(r.Context(), cookie.Value)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": authenticated, "authRequired": true})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	if !s.allowLogin(r.RemoteAddr) {
		w.Header().Set("Retry-After", strconv.Itoa(int(application.LoginRetryAfter.Seconds())))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"message": "尝试次数过多，请稍后重试"})
		return
	}
	var body struct {
		Password string `json:"password"`
		Token    string `json:"token"`
	}
	if !decode(w, r, &body) {
		return
	}
	credential := body.Password
	if credential == "" {
		// Older clients called the configured management credential a token.
		credential = body.Token
	}
	session, err := s.auth.Login(r.Context(), r.RemoteAddr, credential)
	if err != nil {
		status, message := http.StatusInternalServerError, "无法保存登录会话"
		switch {
		case errors.Is(err, application.ErrInvalidPassword):
			status, message = http.StatusUnauthorized, "登录密码错误"
		case errors.Is(err, application.ErrSessionCreate):
			message = "无法创建登录会话"
		}
		writeJSON(w, status, map[string]string{"message": message})
		return
	}
	setSessionCookie(w, r, session.Token, session.Expires)
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := s.auth.Logout(r.Context(), cookie.Value); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "could not end session"})
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: r.TLS != nil || strings.HasPrefix(canonicalOrigin(strings.TrimSpace(os.Getenv("EASYBOT_PUBLIC_ORIGIN"))), "https://"), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

// Keep the package-local entry point used by existing tests. All rate policy and
// state live in application.Auth; the lock only supports a zero-value test server.
func (s *server) allowLogin(remote string) bool {
	s.loginMu.Lock()
	if s.auth == nil {
		s.auth = application.NewAuth(s.store, "", "")
	}
	auth := s.auth
	s.loginMu.Unlock()
	return auth.AllowLogin(remote)
}

// Compatibility helper for existing API session fixtures.
func sessionHash(token string) string { return application.SessionHash(token) }

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", Expires: expires, MaxAge: int(time.Until(expires).Seconds()), HttpOnly: true, Secure: r.TLS != nil || strings.HasPrefix(canonicalOrigin(strings.TrimSpace(os.Getenv("EASYBOT_PUBLIC_ORIGIN"))), "https://"), SameSite: http.SameSiteStrictMode})
}
