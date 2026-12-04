package webui

import (
	"context"
	"net/http"
	"sync"

	"xboost/internal/ipdata"
)

type ipRefreshStatus struct {
	Running   bool   `json:"running"`
	File      string `json:"file"`
	Total     int    `json:"total"`
	Processed int    `json:"processed"`
	Updated   int    `json:"updated"`
	Failed    int    `json:"failed"`
	Error     string `json:"error,omitempty"`
}

func (s *Server) RegisterIPRefresh(ctx context.Context, dataDir string) {
	s.registerIPRefresh(ctx, func(ctx context.Context, report func(ipdata.RefreshEvent)) error {
		return ipdata.Refresh(ctx, dataDir, report)
	})
}

func (s *Server) registerIPRefresh(ctx context.Context, refresh func(context.Context, func(ipdata.RefreshEvent)) error) {
	var mu sync.Mutex
	var status ipRefreshStatus
	s.api.HandleFunc("GET /api/v1/ip-refresh", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		current := status
		mu.Unlock()
		writeJSON(w, current)
	})
	s.api.HandleFunc("POST /api/v1/ip-refresh", s.sameOriginWrite(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		if status.Running {
			mu.Unlock()
			writeAPIError(w, http.StatusConflict, "refresh_running")
			return
		}
		if ctx.Err() != nil {
			mu.Unlock()
			writeAPIError(w, http.StatusServiceUnavailable, "refresh_unavailable")
			return
		}
		status = ipRefreshStatus{Running: true}
		mu.Unlock()
		go func() {
			err := refresh(ctx, func(event ipdata.RefreshEvent) {
				mu.Lock()
				defer mu.Unlock()
				status.Total = event.Total
				status.File = event.File
				if event.Done {
					status.Processed++
					if event.Updated {
						status.Updated++
					} else {
						status.Failed++
					}
					status.File = ""
				}
			})
			mu.Lock()
			status.Running = false
			status.File = ""
			if err != nil {
				status.Error = "refresh_failed"
			}
			mu.Unlock()
		}()
		w.WriteHeader(http.StatusAccepted)
	}))
}
