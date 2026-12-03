package redir

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Stats aggregates redirect counters for status reporting.
type Stats struct {
	Redirects atomic.Int64
	NotFound  atomic.Int64
}

// Server is the HTTP redirect server.
type Server struct {
	Region string
	Log    *slog.Logger
	Stats  Stats

	srv *http.Server
}

// New creates the server (listen happens in ListenAndServe).
func New() *Server {
	s := &Server{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handler)
	s.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	return s
}

// handler sends a 302 for mapped hosts and 404 otherwise. Host is matched
// port-stripped and lowercased.
func (s *Server) handler(w http.ResponseWriter, r *http.Request) {
	host := strings.ToLower(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if target, ok := RedirectTarget(host, s.Region); ok {
		location := "http://" + target + r.URL.Path
		if r.URL.RawQuery != "" {
			location += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", location)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusFound)
		_, _ = w.Write([]byte("302 Moved Temporarily"))
		s.Stats.Redirects.Add(1)
		if s.Log != nil {
			s.Log.Info("http 302", "host", host, "target", target)
		}
		return
	}
	http.NotFound(w, r)
	s.Stats.NotFound.Add(1)
}

// ListenAndServe serves on ip:port until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context, listenIP string, port int) error {
	addr := net.JoinHostPort(listenIP, strconv.Itoa(port))
	if listenIP == "" {
		addr = ":" + strconv.Itoa(port)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen tcp %s: %w", addr, err)
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.srv.Shutdown(shutdownCtx)
		_ = ln.Close()
	}()
	if err := s.srv.Serve(ln); err != nil && ctx.Err() == nil {
		return fmt.Errorf("http serve: %w", err)
	}
	return nil
}
