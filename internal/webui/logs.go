package webui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

const logPageLimit = 100
const logEntryLimit = 4096

type logEntry struct {
	Seq   uint64          `json:"seq"`
	Time  time.Time       `json:"time"`
	Level string          `json:"level"`
	Msg   string          `json:"msg"`
	Attrs json.RawMessage `json:"attrs"`
}

type logPage struct {
	Epoch   string     `json:"epoch"`
	Next    uint64     `json:"next"`
	Gap     bool       `json:"gap"`
	Entries []logEntry `json:"entries"`
}

type LogBuffer struct {
	mu     sync.Mutex
	epoch  string
	ring   []logEntry
	latest uint64
}

func NewLogBuffer(capacity int) *LogBuffer {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(err)
	}
	return &LogBuffer{epoch: hex.EncodeToString(id[:]), ring: make([]logEntry, capacity)}
}

func (b *LogBuffer) Wrap(primary slog.Handler, level slog.Level) slog.Handler {
	capture := slog.NewJSONHandler(logWriter{b}, &slog.HandlerOptions{Level: level}).WithGroup("attrs")
	return &logTee{primary: primary, capture: capture}
}

type logTee struct{ primary, capture slog.Handler }

func (t *logTee) Enabled(ctx context.Context, level slog.Level) bool {
	return t.primary.Enabled(ctx, level) || t.capture.Enabled(ctx, level)
}
func (t *logTee) Handle(ctx context.Context, r slog.Record) error {
	var primary, capture error
	if t.capture.Enabled(ctx, r.Level) {
		capture = t.capture.Handle(ctx, r.Clone())
	}
	if t.primary.Enabled(ctx, r.Level) {
		primary = t.primary.Handle(ctx, r)
	}
	return errors.Join(primary, capture)
}
func (t *logTee) WithAttrs(a []slog.Attr) slog.Handler {
	copyForCapture := append([]slog.Attr(nil), a...)
	return &logTee{primary: t.primary.WithAttrs(a), capture: t.capture.WithAttrs(copyForCapture)}
}
func (t *logTee) WithGroup(name string) slog.Handler {
	return &logTee{primary: t.primary.WithGroup(name), capture: t.capture.WithGroup(name)}
}

type logWriter struct{ buffer *LogBuffer }

func (w logWriter) Write(data []byte) (int, error) {
	var entry logEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return 0, err
	}
	if len(entry.Attrs) == 0 {
		entry.Attrs = json.RawMessage("{}")
	}
	w.buffer.append(entry)
	return len(data), nil
}

func (b *LogBuffer) append(entry logEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.latest++
	entry.Seq = b.latest
	data, err := json.Marshal(entry)
	if err != nil || len(data) > logEntryLimit {
		entry.Msg = "日志过长（已截断）"
		entry.Attrs = json.RawMessage("{}")
	}
	b.ring[(entry.Seq-1)%uint64(len(b.ring))] = entry
}

func (b *LogBuffer) page(epoch string, after uint64) logPage {
	b.mu.Lock()
	defer b.mu.Unlock()
	capacity := uint64(len(b.ring))
	oldest := b.latest - min(b.latest, capacity)
	gap := epoch != "" && (epoch != b.epoch || after < oldest || after > b.latest)
	if epoch == "" || gap {
		after = b.latest - min(b.latest, min(capacity, logPageLimit))
	}
	next := after + min(b.latest-after, logPageLimit)
	list := make([]logEntry, 0, next-after)
	for i := after; i < next; i++ {
		list = append(list, b.ring[i%capacity])
	}
	return logPage{Epoch: b.epoch, Next: next, Gap: gap, Entries: list}
}

func (s *Server) RegisterLogs(buffer *LogBuffer) {
	s.api.HandleFunc("GET /api/v1/logs", func(w http.ResponseWriter, r *http.Request) {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q["epoch"]) > 1 || len(q["after"]) > 1 {
			http.Error(w, "Invalid log cursor", 400)
			return
		}
		epoch := q.Get("epoch")
		var after uint64
		if q.Has("after") || q.Has("epoch") {
			after, err = strconv.ParseUint(q.Get("after"), 10, 64)
			if err != nil || epoch == "" {
				http.Error(w, "Invalid log cursor", 400)
				return
			}
		}
		writeJSON(w, buffer.page(epoch, after))
	})
}
