package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func fetchLogs(t *testing.T, s *Server, query string) logPage {
	t.Helper()
	r := httptest.NewRequest("GET", "/api/v1/logs"+query, nil)
	r.Host = testAuthority
	r.Header.Set("Authorization", testAuth)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	var page logPage
	if w.Code != 200 {
		t.Fatalf("logs: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestLogCursor(t *testing.T) {
	a := testApp(t)
	buf := NewLogBuffer(2)
	s := New(a, testAuthority, testPassword, false)
	s.RegisterLogs(buf)
	first := fetchLogs(t, s, "")
	log := slog.New(buf.Wrap(slog.DiscardHandler, slog.LevelInfo))
	for i := 1; i <= 4; i++ {
		log.Info(fmt.Sprint(i))
	}
	page := fetchLogs(t, s, "?epoch="+first.Epoch+"&after=1")
	if !page.Gap || len(page.Entries) != 2 || page.Entries[0].Seq != 3 || page.Entries[1].Seq != 4 || page.Next != 4 {
		t.Fatalf("old cursor: %+v", page)
	}
	page = fetchLogs(t, s, "?epoch="+first.Epoch+"&after=4")
	if page.Gap || page.Next != 4 || len(page.Entries) != 0 || page.Entries == nil {
		t.Fatalf("latest cursor: %+v", page)
	}
	buf2 := NewLogBuffer(2)
	s2 := New(a, testAuthority, testPassword, false)
	s2.RegisterLogs(buf2)
	slog.New(buf2.Wrap(slog.DiscardHandler, slog.LevelInfo)).Info("restart")
	page = fetchLogs(t, s2, "?epoch="+first.Epoch+"&after=1")
	if !page.Gap || page.Epoch == first.Epoch || page.Next != 1 || len(page.Entries) != 1 {
		t.Fatalf("old epoch: %+v", page)
	}
}

func TestLogHandler(t *testing.T) {
	var output bytes.Buffer
	buf := NewLogBuffer(10)
	log := slog.New(buf.Wrap(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo}), slog.LevelInfo)).With("server", "local").WithGroup("request").With("route", "dns")
	log.Debug("omit")
	log.Info("<b>literal</b>", "count", 2)
	log.Warn(strings.Repeat("long", 2000))
	s := New(testApp(t), testAuthority, testPassword, false)
	s.RegisterLogs(buf)
	p := fetchLogs(t, s, "")
	if len(p.Entries) != 2 {
		t.Fatalf("got %d entries", len(p.Entries))
	}
	e := p.Entries[0]
	var attrs struct {
		Server  string
		Request struct {
			Route string
			Count int
		}
	}
	if e.Msg != "<b>literal</b>" || e.Level != "INFO" || json.Unmarshal(e.Attrs, &attrs) != nil || attrs.Server != "local" || attrs.Request.Route != "dns" || attrs.Request.Count != 2 {
		t.Fatalf("unexpected captured log: %+v", e)
	}
	over := p.Entries[1]
	b, err := json.Marshal(over)
	if err != nil || len(b) > 4096 || over.Level != "WARN" || over.Seq != 2 || !strings.Contains(over.Msg, "截断") {
		t.Fatalf("log bound: %q, %v", b, err)
	}
	if out := output.String(); strings.Count(out, "\n") != 2 || strings.Contains(out, "omit") || !strings.Contains(out, "request.route=dns") {
		t.Fatalf("primary log was not preserved: %.150s", out)
	}
}

func TestLogsAuth(t *testing.T) {
	buf := NewLogBuffer(4)
	h := buf.Wrap(slog.DiscardHandler, slog.LevelInfo)
	for i, msg := range []string{"first", "second"} {
		if err := h.Handle(context.Background(), slog.NewRecord(time.Unix(int64(2-i), 0), slog.LevelInfo, msg, 0)); err != nil {
			t.Fatal(err)
		}
	}
	s := New(testApp(t), testAuthority, testPassword, false)
	s.RegisterLogs(buf)
	for _, c := range []struct {
		path, auth string
		code       int
	}{{"/api/v1/logs", "", 401}, {"/api/v1/logs?epoch=foo&after=no", testAuth, 400}} {
		r := httptest.NewRequest("GET", c.path, nil)
		r.Host = testAuthority
		r.Header.Set("Authorization", c.auth)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != c.code {
			t.Fatalf("got %d want %d", w.Code, c.code)
		}
	}
	p := fetchLogs(t, s, "")
	if len(p.Entries) != 2 || p.Entries[0].Msg != "first" || p.Entries[1].Msg != "second" {
		t.Fatalf("bad chronological order: %+v", p.Entries)
	}
}
