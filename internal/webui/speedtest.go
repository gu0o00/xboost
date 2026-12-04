package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"xboost/internal/app"
	"xboost/internal/ipdata"
	"xboost/internal/rules"
	"xboost/internal/speedtest"
)

const speedtestBodyLimit = 2 << 10
const speedtestMaxBytes = 2 << 20

func (s *Server) RegisterSpeedtests(ctx context.Context, dataDir string) {
	load := func(profile speedtest.Profile, filters speedtest.CandidateFilters) ([]ipdata.Entry, error) {
		list, err := ipdata.Load(dataDir, profile.List)
		if err != nil {
			return nil, err
		}
		return speedtest.WebCandidates(list, filters)
	}
	measure := func(ctx context.Context, run speedtestRun, emit func(speedtest.ProbeEvent)) {
		runner := speedtest.Runner{Entries: run.Entries, URL: run.Profile.URL, Concurrency: run.Options.Concurrency, Timeout: time.Duration(run.Options.TimeoutSeconds) * time.Second, RangeMB: 2}
		runner.RunLimitedProgress(ctx, speedtestMaxBytes, emit)
	}
	s.registerSpeedtests(newSpeedtestJobs(ctx, load, measure))
}

func (s *Server) registerSpeedtests(jobs *speedtestJobs) {
	s.api.HandleFunc("GET /api/v1/speedtests/current", func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		for key, values := range query {
			if len(values) != 1 || key != "job_id" && key != "after" {
				writeAPIError(w, http.StatusBadRequest, "invalid_request")
				return
			}
		}
		after := 0
		if query.Has("after") {
			after, err = strconv.Atoi(query.Get("after"))
			if err != nil {
				writeAPIError(w, http.StatusBadRequest, "invalid_request")
				return
			}
		}
		writeSpeedtestJob(w, http.StatusOK, jobs.snapshot(query.Get("job_id"), after))
	})
	s.api.HandleFunc("GET /api/v1/speedtests/candidates", func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		for key, values := range query {
			if len(values) != 1 || key != "service" && key != "carrier" && key != "region" {
				writeAPIError(w, http.StatusBadRequest, "invalid_request")
				return
			}
		}
		profile, ok := resolveBenchmark(w, query.Get("service"))
		if !ok {
			return
		}
		entries, err := jobs.load(profile, speedtest.CandidateFilters{Carrier: query.Get("carrier"), Region: query.Get("region")})
		if err != nil {
			writeSpeedtestFailure(w, err)
			return
		}
		writeJSON(w, struct {
			Count        int   `json:"count"`
			MaxBodyBytes int64 `json:"max_body_bytes"`
		}{len(entries), int64(len(entries)) * speedtestMaxBytes})
	})
	s.api.HandleFunc("POST /api/v1/speedtests", s.sameOriginWrite(func(w http.ResponseWriter, r *http.Request) {
		fields, ok := readSpeedtestBody(w, r)
		if !ok {
			return
		}
		var service string
		var expectedCount int
		var filters speedtest.CandidateFilters
		options := speedtestOptions{Concurrency: 2, TimeoutSeconds: 6}
		for key, raw := range fields {
			var target any
			switch key {
			case "service":
				target = &service
			case "carrier":
				target = &filters.Carrier
			case "region":
				target = &filters.Region
			case "expected_count":
				target = &expectedCount
			case "concurrency":
				target = &options.Concurrency
			case "timeout_seconds":
				target = &options.TimeoutSeconds
			}
			if target == nil || bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, target) != nil {
				writeAPIError(w, http.StatusBadRequest, "invalid_request")
				return
			}
		}
		if expectedCount <= 0 || options.Concurrency < 1 || options.Concurrency > 4 || options.TimeoutSeconds < 1 || options.TimeoutSeconds > 30 {
			writeAPIError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		profile, ok := resolveBenchmark(w, service)
		if !ok {
			return
		}
		job, err := jobs.start(service, profile, filters, expectedCount, options)
		if err != nil {
			writeSpeedtestFailure(w, err)
			return
		}
		writeSpeedtestJob(w, http.StatusAccepted, job)
	}))
	s.api.HandleFunc("DELETE /api/v1/speedtests/{id}", s.sameOriginWrite(func(w http.ResponseWriter, r *http.Request) {
		switch err := jobs.cancel(r.PathValue("id")); {
		case errors.Is(err, errJobNotFound):
			writeAPIError(w, http.StatusNotFound, "job_not_found")
		case errors.Is(err, errJobNotRunning):
			writeAPIError(w, http.StatusConflict, "job_not_running")
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	s.api.HandleFunc("POST /api/v1/speedtests/{id}/apply", s.sameOriginWrite(func(w http.ResponseWriter, r *http.Request) {
		s.applySpeedtest(w, r, jobs)
	}))
}

func resolveBenchmark(w http.ResponseWriter, service string) (speedtest.Profile, bool) {
	if rules.ByKey(service) == nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request")
		return speedtest.Profile{}, false
	}
	profile, ok := benchmarkProfile(service)
	if !ok {
		writeAPIError(w, http.StatusUnprocessableEntity, "benchmark_unavailable")
	}
	return profile, ok
}

func writeSpeedtestFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errJobBusy):
		writeAPIError(w, http.StatusConflict, "job_busy")
	case errors.Is(err, errCandidatesChanged):
		writeAPIError(w, http.StatusConflict, "candidates_changed")
	case errors.Is(err, errNoCandidates):
		writeAPIError(w, http.StatusUnprocessableEntity, "no_candidates")
	case errors.Is(err, speedtest.ErrInvalidRegion), errors.Is(err, speedtest.ErrInvalidCarrier):
		writeAPIError(w, http.StatusBadRequest, "invalid_request")
	default:
		writeAPIError(w, http.StatusServiceUnavailable, "benchmark_failed")
	}
}

func (s *Server) sameOriginWrite(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Values("Origin")
		if len(origin) != 1 || origin[0] != s.origin {
			writeAPIError(w, http.StatusForbidden, "forbidden_origin")
			return
		}
		next(w, r)
	}
}

func (s *Server) applySpeedtest(w http.ResponseWriter, r *http.Request, jobs *speedtestJobs) {
	match := r.Header.Values("If-Match")
	if len(match) == 0 {
		writeAPIError(w, http.StatusPreconditionRequired, "missing_revision")
		return
	}
	if len(match) != 1 || !validRevision(match[0]) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	fields, ok := readSpeedtestBody(w, r)
	if !ok {
		return
	}
	var resultID *int
	if len(fields) != 1 || json.Unmarshal(fields["result_id"], &resultID) != nil || resultID == nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	jobs.applyMu.Lock()
	defer jobs.applyMu.Unlock()
	service, ip, err := jobs.selected(r.PathValue("id"), *resultID)
	if errors.Is(err, errJobNotFound) {
		writeAPIError(w, http.StatusNotFound, "job_not_found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, "result_unusable")
		return
	}
	mapping, revision, err := s.app.ReadMappingConfig()
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, "config_unavailable")
		return
	}
	if revision != match[0][1:65] {
		writeAPIError(w, http.StatusConflict, "config_conflict")
		return
	}
	mapping.ServiceIPs[service] = ip
	newRevision, err := s.app.UpdateMappingConfig(mapping, revision)
	switch {
	case errors.Is(err, app.ErrConfigConflict):
		writeAPIError(w, http.StatusConflict, "config_conflict")
	case err != nil:
		writeAPIError(w, http.StatusServiceUnavailable, "config_unavailable")
	default:
		w.Header().Set("ETag", `"`+newRevision+`"`)
		w.WriteHeader(http.StatusNoContent)
	}
}

func readSpeedtestBody(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, bool) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeAPIError(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return nil, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, speedtestBodyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "body_too_large")
		} else {
			writeAPIError(w, http.StatusBadRequest, "invalid_request")
		}
		return nil, false
	}
	fields, err := readJSONObject(data)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request")
		return nil, false
	}
	return fields, true
}

func writeSpeedtestJob(w http.ResponseWriter, status int, job *speedtestJob) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, struct {
		Job *speedtestJob `json:"job"`
	}{job})
}
