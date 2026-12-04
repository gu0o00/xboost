package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"xboost/internal/ipdata"
)

func TestIPRefreshProgress(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	s := New(testApp(t), testAuthority, testPassword, false)
	s.registerIPRefresh(ctx, func(ctx context.Context, report func(ipdata.RefreshEvent)) error {
		report(ipdata.RefreshEvent{File: "IP.XboxCn1.txt", Total: 2})
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		report(ipdata.RefreshEvent{File: "IP.XboxCn1.txt", Total: 2, Done: true, Updated: true})
		report(ipdata.RefreshEvent{File: "IP.XboxCn2.txt", Total: 2})
		report(ipdata.RefreshEvent{File: "IP.XboxCn2.txt", Total: 2, Done: true})
		return nil
	})
	req := func(method, auth, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/ip-refresh", nil)
		req.Host = testAuthority
		req.Header.Set("Origin", origin)
		req.Header.Set("Authorization", auth)
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, req)
		return rr
	}
	origin := "http://" + testAuthority
	if rr := req(http.MethodPost, "", origin); rr.Code != 401 {
		t.Fatalf("anonymous start = %d", rr.Code)
	}
	if rr := req(http.MethodPost, testAuth, "http://other.test"); rr.Code != 403 {
		t.Fatalf("cross-origin start = %d", rr.Code)
	}
	if rr := req(http.MethodPost, testAuth, origin); rr.Code != 202 {
		t.Fatalf("start = %d %s", rr.Code, rr.Body)
	}
	read := func(done bool) ipRefreshStatus {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			rr := req(http.MethodGet, testAuth, origin)
			var state ipRefreshStatus
			if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &state) != nil {
				t.Fatalf("status = %d %s", rr.Code, rr.Body)
			}
			if (state.Running && state.File != "" && !done) || (!state.Running && done) {
				return state
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("refresh state was not published")
		return ipRefreshStatus{}
	}
	state := read(false)
	if state.File != "IP.XboxCn1.txt" || state.Total != 2 || state.Processed != 0 {
		t.Fatalf("progress = %+v", state)
	}
	if rr := req(http.MethodPost, testAuth, origin); rr.Code != 409 {
		t.Fatalf("parallel start = %d", rr.Code)
	}
	close(release)
	state = read(true)
	if state.Total != 2 || state.Processed != 2 || state.Updated != 1 || state.Failed != 1 || state.Error != "" {
		t.Fatalf("result = %+v", state)
	}
}
