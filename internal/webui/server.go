package webui

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"xboost/internal/app"
)

//go:embed static/*
var assets embed.FS

var index = template.Must(template.ParseFS(assets, "static/index.html"))

type Server struct {
	app           *app.App
	authority     string
	origin        string
	tokenDigest   [sha256.Size]byte
	warnPlainHTTP bool
	api           *http.ServeMux
}

func New(a *app.App, authority, password string, warnPlainHTTP bool) *Server {
	s := &Server{app: a, authority: authority, origin: "http://" + authority, warnPlainHTTP: warnPlainHTTP, api: http.NewServeMux(), tokenDigest: sha256.Sum256([]byte(base64.RawURLEncoding.EncodeToString([]byte(password))))}
	s.api.HandleFunc("GET /api/v1/status", func(w http.ResponseWriter, _ *http.Request) {
		sampledAt := time.Now()
		status := a.Status()
		w.Header().Set("X-Xboost-Sample-Time", strconv.FormatInt(sampledAt.UnixMilli(), 10))
		writeJSON(w, status)
	})
	return s
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		if site := r.Header.Get("Sec-Fetch-Site"); r.Host != s.authority || site == "cross-site" || site == "same-site" {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			if !s.authorized(r.Header.Values("Authorization")) {
				h.Set("WWW-Authenticate", "Bearer")
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			s.api.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/":
			h.Set("Content-Type", "text/html; charset=utf-8")
			_ = index.Execute(w, s.warnPlainHTTP)
		case "/app.js", "/style.css", "/bootstrap.min.css", "/bootstrap.LICENSE.txt":
			contentType := "text/plain; charset=utf-8"
			switch r.URL.Path {
			case "/app.js":
				contentType = "text/javascript; charset=utf-8"
			case "/style.css", "/bootstrap.min.css":
				contentType = "text/css; charset=utf-8"
			}
			data, err := assets.ReadFile("static" + r.URL.Path)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			h.Set("Content-Type", contentType)
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	})
}

func (s *Server) authorized(values []string) bool {
	if len(values) != 1 {
		return false
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return false
	}
	digest := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(digest[:], s.tokenDigest[:]) == 1
}

func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan struct{})
	defer close(done)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if srv.Shutdown(shutdown) != nil {
				_ = srv.Close()
			}
		case <-done:
		}
	}()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		<-stopped
		return nil
	}
	return err
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
