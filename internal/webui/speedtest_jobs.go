package webui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"time"

	"xboost/internal/ipdata"
	"xboost/internal/speedtest"
)

const (
	jobRunning    = "running"
	jobCancelling = "cancelling"
	jobCompleted  = "completed"
	jobCancelled  = "cancelled"
	jobFailed     = "failed"
)

var (
	errJobBusy           = errors.New("speedtest already running")
	errNoCandidates      = errors.New("no speedtest candidates")
	errCandidatesChanged = errors.New("speedtest candidate count changed")
	errJobNotFound       = errors.New("speedtest job not found")
	errJobNotRunning     = errors.New("speedtest job not running")
	errResultUnusable    = errors.New("speedtest result unusable")
)

type speedtestRow struct {
	ID         int      `json:"id"`
	IP         string   `json:"ip"`
	Location   string   `json:"location"`
	SpeedMiBPS float64  `json:"speed_mibps"`
	RTTMS      *float64 `json:"rtt_ms"`
	TTL        *int     `json:"ttl"`
	Bytes      int64    `json:"bytes"`
	Error      *string  `json:"error"`
}

type speedtestOptions struct {
	Concurrency    int `json:"concurrency"`
	TimeoutSeconds int `json:"timeout_seconds"`
}

type speedtestRun struct {
	Profile speedtest.Profile
	Entries []ipdata.Entry
	Options speedtestOptions
}

type activeProbe struct {
	ID int    `json:"id"`
	IP string `json:"ip"`
}

type speedtestJob struct {
	ID      string `json:"id"`
	Service string `json:"service"`
	Carrier string `json:"carrier"`
	Region  string `json:"region"`
	State   string `json:"state"`
	Total   int    `json:"total"`
	speedtestOptions
	Queued     int            `json:"queued"`
	Active     []activeProbe  `json:"active"`
	Completed  int            `json:"completed"`
	Succeeded  int            `json:"succeeded"`
	Failed     int            `json:"failed"`
	Untested   int            `json:"untested"`
	NextCursor int            `json:"next_cursor"`
	Results    []speedtestRow `json:"results"`
}

type speedtestJobs struct {
	ctx     context.Context
	load    func(speedtest.Profile, speedtest.CandidateFilters) ([]ipdata.Entry, error)
	measure func(context.Context, speedtestRun, func(speedtest.ProbeEvent))

	applyMu   sync.Mutex // Orders replacement publication with config commits, without blocking polling.
	mu        sync.Mutex
	starting  bool
	current   *speedtestJob
	cancelRun context.CancelFunc
}

func newSpeedtestJobs(ctx context.Context, load func(speedtest.Profile, speedtest.CandidateFilters) ([]ipdata.Entry, error), measure func(context.Context, speedtestRun, func(speedtest.ProbeEvent))) *speedtestJobs {
	return &speedtestJobs{ctx: ctx, load: load, measure: measure}
}

func (j *speedtestJobs) start(service string, profile speedtest.Profile, filters speedtest.CandidateFilters, expectedCount int, options speedtestOptions) (*speedtestJob, error) {
	j.mu.Lock()
	if j.starting || j.current != nil && (j.current.State == jobRunning || j.current.State == jobCancelling) {
		j.mu.Unlock()
		return nil, errJobBusy
	}
	j.starting = true
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		j.starting = false
		j.mu.Unlock()
	}()

	ctx, cancel := context.WithCancel(j.ctx)
	entries, err := j.load(profile, filters)
	if err != nil {
		cancel()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		cancel()
		return nil, err
	}
	if len(entries) == 0 {
		cancel()
		return nil, errNoCandidates
	}
	if len(entries) != expectedCount {
		cancel()
		return nil, errCandidatesChanged
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		cancel()
		return nil, err
	}
	job := speedtestJob{
		ID: hex.EncodeToString(id[:]), Service: service, State: jobRunning,
		Carrier: filters.Carrier, Region: filters.Region, Total: len(entries),
		speedtestOptions: options, Queued: len(entries), Active: []activeProbe{}, Results: []speedtestRow{},
	}
	snapshot := job
	j.applyMu.Lock()
	defer j.applyMu.Unlock()
	if err := ctx.Err(); err != nil {
		cancel()
		return nil, err
	}
	j.mu.Lock()
	j.current = &job
	j.cancelRun = cancel
	j.mu.Unlock()
	go func() {
		defer cancel()
		j.measure(ctx, speedtestRun{Profile: profile, Entries: entries, Options: options}, func(event speedtest.ProbeEvent) {
			j.mu.Lock()
			defer j.mu.Unlock()
			if job.State != jobRunning || ctx.Err() != nil {
				return
			}
			id := event.Index + 1
			if event.Result == nil {
				job.Queued--
				job.Active = append(job.Active, activeProbe{ID: id, IP: entries[event.Index].IP.String()})
				return
			}
			job.Active = slices.DeleteFunc(job.Active, func(probe activeProbe) bool { return probe.ID == id })
			row := speedtestResultRow(id, *event.Result)
			job.Results = append(job.Results, row)
			job.Completed++
			if row.Error == nil {
				job.Succeeded++
			} else {
				job.Failed++
			}
		})
		j.mu.Lock()
		defer j.mu.Unlock()
		switch {
		case job.State == jobCancelling || errors.Is(ctx.Err(), context.Canceled):
			job.State = jobCancelled
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			job.State = jobFailed
		default:
			job.State = jobCompleted
		}
		job.Untested = job.Total - job.Completed
		job.Queued = 0
		job.Active = []activeProbe{}
		j.cancelRun = nil
	}()
	return &snapshot, nil
}

func (j *speedtestJobs) snapshot(jobID string, after int) *speedtestJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.current == nil {
		return nil
	}
	copy := *j.current
	if copy.ID != jobID || after < 0 || after > len(copy.Results) {
		after = 0
	}
	copy.NextCursor = len(copy.Results)
	copy.Active = append([]activeProbe{}, copy.Active...)
	copy.Results = append([]speedtestRow{}, copy.Results[after:]...)
	return &copy
}

func (j *speedtestJobs) cancel(id string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.current == nil || j.current.ID != id {
		return errJobNotFound
	}
	switch j.current.State {
	case jobRunning:
		j.current.State = jobCancelling
		j.cancelRun()
	case jobCancelling:
	default:
		return errJobNotRunning
	}
	return nil
}

func (j *speedtestJobs) selected(id string, resultID int) (service, ip string, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	job := j.current
	if job == nil || job.ID != id {
		return "", "", errJobNotFound
	}
	if job.State != jobCompleted {
		return "", "", errResultUnusable
	}
	for _, row := range job.Results {
		if row.ID == resultID && row.Error == nil {
			return job.Service, row.IP, nil
		}
	}
	return "", "", errResultUnusable
}

func speedtestResultRow(id int, res speedtest.Result) speedtestRow {
	row := speedtestRow{ID: id, IP: res.IP.String(), Location: res.Location, SpeedMiBPS: res.SpeedMiBPS, Bytes: res.Bytes}
	if res.RTT > 0 {
		ms := float64(res.RTT) / float64(time.Millisecond)
		row.RTTMS = &ms
	}
	if res.TTL > 0 {
		ttl := res.TTL
		row.TTL = &ttl
	}
	if res.Err != nil || res.IP.To4() == nil || res.Bytes <= 0 || res.SpeedMiBPS <= 0 {
		kind := "download_failed"
		if errors.Is(res.Err, context.DeadlineExceeded) {
			kind = "timeout"
		}
		row.Error = &kind
	}
	return row
}
