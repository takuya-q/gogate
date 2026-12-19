package balancer

import (
	"context"
	"log/slog"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultHealthCheckInterval = 5 * time.Second
	defaultDialTimeout         = 2 * time.Second
)

type Backend struct {
	URL   string
	Alive bool
	mux   sync.RWMutex
}

func (b *Backend) SetAlive(alive bool) {
	b.mux.Lock()
	b.Alive = alive
	b.mux.Unlock()
}

func (b *Backend) IsAlive() bool {
	b.mux.RLock()
	alive := b.Alive
	b.mux.RUnlock()
	return alive
}

type RoundRobin struct {
	backends []*Backend
	current  uint64
	interval time.Duration
}

func NewRoundRobin(ctx context.Context, urls []string) *RoundRobin {
	return NewRoundRobinWithInterval(ctx, urls, defaultHealthCheckInterval)
}

func NewRoundRobinWithInterval(ctx context.Context, urls []string, interval time.Duration) *RoundRobin {
	if interval <= 0 {
		interval = defaultHealthCheckInterval
	}
	backends := make([]*Backend, 0, len(urls))
	for _, u := range urls {
		backends = append(backends, &Backend{URL: u, Alive: true})
	}
	rr := &RoundRobin{
		backends: backends,
		interval: interval,
	}
	go rr.healthCheckLoop(ctx)
	return rr
}

func (r *RoundRobin) Next() string {
	if len(r.backends) == 0 {
		return ""
	}
	for i := 0; i < len(r.backends); i++ {
		next := atomic.AddUint64(&r.current, 1)
		idx := (next - 1) % uint64(len(r.backends))
		if r.backends[idx].IsAlive() {
			return r.backends[idx].URL
		}
	}
	return ""
}

func (r *RoundRobin) healthCheckLoop(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.checkAll(ctx)
		}
	}
}

func (r *RoundRobin) checkAll(ctx context.Context) {
	dialer := net.Dialer{Timeout: defaultDialTimeout}
	for _, b := range r.backends {
		if ctx.Err() != nil {
			return
		}
		u, err := url.Parse(b.URL)
		if err != nil {
			continue
		}

		conn, err := dialer.DialContext(ctx, "tcp", u.Host)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if b.IsAlive() {
				slog.Warn("Backend is DOWN", "url", b.URL)
				b.SetAlive(false)
			}
		} else {
			if closeErr := conn.Close(); closeErr != nil {
				slog.Warn("Failed to close health check connection", "url", b.URL, "error", closeErr)
			}
			if !b.IsAlive() {
				slog.Info("Backend is UP", "url", b.URL)
				b.SetAlive(true)
			}
		}
	}
}
