// Package requestshape records gateway structure. Instruction text requires
// a separate opt-in for the original ingress group.
package requestshape

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

type Settings struct {
	Enabled             bool    `json:"enabled"`
	Scope               string  `json:"scope"`
	GroupIDs            []int64 `json:"group_ids"`
	CaptureInstructions bool    `json:"capture_instructions"`
	InstructionScope    string  `json:"instruction_scope"`
	InstructionGroupIDs []int64 `json:"instruction_group_ids"`
}

type Status struct {
	Configured    bool       `json:"configured"`
	Active        bool       `json:"active"`
	QueueDepth    int        `json:"queue_depth"`
	Dropped       uint64     `json:"dropped"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	LastRefreshAt *time.Time `json:"last_refresh_at"`
	Revision      int64      `json:"revision"`
}

const (
	queueBudget   = 32 << 20
	batchLimit    = 4_000_000
	flushInterval = 30 * time.Second
	maxAge        = 30 * time.Second
)

var current atomic.Pointer[exporter]

type exporter struct {
	endpoint, token, version, env string
	client                        *http.Client
	mu                            sync.Mutex
	snapshot                      atomic.Pointer[snapshot]
	dropped                       atomic.Uint64
	success                       atomic.Pointer[time.Time]
}

type snapshot struct {
	Settings
	revision  int64
	refreshed time.Time
	run       *delivery
}

type delivery struct {
	owner      *exporter
	ctx        context.Context
	cancel     context.CancelFunc
	submitting sync.RWMutex
	queue      chan *record
	bytes      atomic.Int64
	pending    atomic.Int64
	stop       chan struct{}
	done       chan struct{}
}

func (s *snapshot) active() bool {
	return s != nil && s.run != nil && time.Since(s.refreshed) < maxAge && s.run.ctx.Err() == nil
}

// Start is called once by the server. Only a fixed deployment destination is
// accepted. Redirects must never receive the credential or diagnostic data.
func Start(endpoint, token, version, env string) func() {
	endpoint, token = strings.TrimSpace(endpoint), strings.TrimSpace(token)
	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil || token == "" || u.RawQuery != "" || u.Fragment != "" {
		return func() {}
	}
	cloudflare := u.Scheme == "https" && strings.HasSuffix(u.Host, ".ingest.cloudflare.com") && (u.Path == "" || u.Path == "/")
	local := u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")
	if !cloudflare && !local {
		return func() {}
	}
	if env == "" {
		env = "production"
	}
	e := &exporter{endpoint: endpoint, token: token, version: version, env: env, client: &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	current.Store(e)
	return func() {
		if !current.CompareAndSwap(e, nil) {
			return
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if s := e.snapshot.Load(); s != nil && s.run != nil {
			close(s.run.stop)
			timer := time.AfterFunc(3*time.Second, s.run.cancel)
			<-s.run.done
			timer.Stop()
			s.run.cancel()
		}
	}
}

func Apply(cfg Settings) {
	e := current.Load()
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if current.Load() != e {
		return
	}
	cfg.GroupIDs = slices.Clone(cfg.GroupIDs)
	cfg.InstructionGroupIDs = slices.Clone(cfg.InstructionGroupIDs)
	if cfg.Scope != "all" && (cfg.Scope != "selected_groups" || len(cfg.GroupIDs) == 0) {
		cfg.Enabled = false
	}
	next := &snapshot{Settings: cfg, refreshed: time.Now(), revision: 1}
	if old := e.snapshot.Load(); old != nil {
		next.revision = old.revision
		changed := old.Enabled != cfg.Enabled || old.Scope != cfg.Scope || !slices.Equal(old.GroupIDs, cfg.GroupIDs) ||
			old.CaptureInstructions != cfg.CaptureInstructions || old.InstructionScope != cfg.InstructionScope ||
			!slices.Equal(old.InstructionGroupIDs, cfg.InstructionGroupIDs)
		if changed {
			next.revision++
		}
		if old.run != nil {
			// Drop pending instruction text and invalidate long-lived spans
			// when either scope changes. Periodic refreshes keep the queue.
			if cfg.Enabled && old.active() && (!old.CaptureInstructions || !changed) {
				next.run = old.run
			} else {
				old.run.cancel()
			}
		}
	}
	if cfg.Enabled && next.run == nil {
		ctx, cancel := context.WithCancel(context.Background())
		next.run = &delivery{owner: e, ctx: ctx, cancel: cancel, queue: make(chan *record, 8192), stop: make(chan struct{}), done: make(chan struct{})}
		e.snapshot.Store(next)
		go next.run.loop()
		return
	}
	e.snapshot.Store(next)
}

func CurrentStatus() Status {
	e := current.Load()
	if e == nil {
		return Status{}
	}
	status := Status{Configured: true, Dropped: e.dropped.Load(), LastSuccessAt: e.success.Load()}
	if s := e.snapshot.Load(); s != nil {
		status.Active = s.active()
		status.Revision = s.revision
		status.LastRefreshAt = &s.refreshed
		if s.run != nil {
			status.QueueDepth = int(s.run.pending.Load())
		}
	}
	return status
}

func (d *delivery) valid() bool {
	s := d.owner.snapshot.Load()
	return s.active() && s.run == d
}

func (d *delivery) submit(r *record) {
	// A user request must never wait for shutdown or an in-flight POST.
	if !d.submitting.TryRLock() {
		return
	}
	defer d.submitting.RUnlock()
	if !d.valid() || current.Load() != d.owner {
		return
	}
	n := r.cost()
	if d.bytes.Add(n) <= queueBudget {
		d.pending.Add(1)
		select {
		case d.queue <- r:
			return
		default:
			d.pending.Add(-1)
		}
	}
	d.bytes.Add(-n)
	d.owner.dropped.Add(1)
}

func (d *delivery) loop() {
	defer close(d.done)
	defer func() {
		// An interrupted stream can retain its trace long after disable. Clear
		// references to any queued rows while excluding the last racing sender.
		d.cancel()
		d.submitting.Lock()
		for len(d.queue) > 0 {
			<-d.queue
		}
		d.bytes.Store(0)
		d.owner.dropped.Add(uint64(d.pending.Swap(0)))
		d.submitting.Unlock()
	}()
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()
	var batch bytes.Buffer
	var count int64
	flush := func() {
		if count == 0 {
			return
		}
		_ = batch.WriteByte(']')
		if !d.valid() || d.owner.send(d.ctx, batch.Bytes()) != nil {
			d.owner.dropped.Add(uint64(count))
		}
		d.pending.Add(-count)
		batch.Reset()
		count = 0
	}
	appendRecord := func(r *record) {
		data, err := json.Marshal(r)
		d.bytes.Add(-r.cost())
		if err != nil || len(data)+2 > batchLimit {
			d.owner.dropped.Add(1)
			d.pending.Add(-1)
			return
		}
		if batch.Len()+len(data)+2 > batchLimit {
			flush()
		}
		if count == 0 {
			_ = batch.WriteByte('[')
		} else {
			_ = batch.WriteByte(',')
		}
		_, _ = batch.Write(data)
		count++
		if batch.Len()+1 >= batchLimit {
			flush()
		}
	}
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-ticker.C:
			if !d.valid() {
				return
			}
			flush()
		case r := <-d.queue:
			appendRecord(r)
		case <-d.stop:
			for len(d.queue) > 0 && d.ctx.Err() == nil {
				appendRecord(<-d.queue)
			}
			flush()
			return
		}
	}
}

var errSend = errors.New("request structure log delivery failed")

// Test sends only a synthetic row, even when collection is switched off.
func Test(ctx context.Context) (string, error) {
	e := current.Load()
	if e == nil {
		return "", errors.New("request structure log is not configured")
	}
	id := uuid.NewString()
	now := time.Now().UnixMilli()
	data, err := json.Marshal([]record{{
		V: 1, Env: e.env, GatewayVersion: e.version, Origin: "test",
		TraceID: id, TraceStartMS: now, StartMS: now, EndMS: now, ExportMS: now, Boundary: "ingress",
		RequestShape:  RequestShape{CaptureState: "unobserved"},
		ResponseShape: ResponseShape{ResponseCaptureState: "not_applicable", Terminal: "test"},
	}})
	if err != nil || e.send(ctx, data) != nil {
		return "", errSend
	}
	return id, nil
}

func (e *exporter) send(ctx context.Context, data []byte) error {
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return errSend
			case <-time.After(500 * time.Millisecond):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(data))
		if err != nil {
			return errSend
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+e.token)
		resp, err := e.client.Do(req)
		if err != nil {
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			now := time.Now().UTC()
			e.success.Store(&now)
			return nil
		}
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
			break
		}
	}
	return errSend
}
