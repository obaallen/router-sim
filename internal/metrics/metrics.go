package metrics

import (
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Collector tracks request metrics.
type Collector struct {
	startTime     time.Time
	totalRequests atomic.Int64
	totalErrors   atomic.Int64
	totalRetries  atomic.Int64

	latencies []time.Duration
	mu        sync.Mutex

	backendCounts map[string]*atomic.Int64
	bcMu          sync.RWMutex
}

// NewCollector creates a new metrics collector.
func NewCollector() *Collector {
	c := &Collector{
		startTime:     time.Now(),
		latencies:     make([]time.Duration, 0, 1000),
		backendCounts: make(map[string]*atomic.Int64),
	}
	return c
}

// RecordRequest records a successful request.
func (c *Collector) RecordRequest(backend string, latency time.Duration) {
	c.totalRequests.Add(1)
	c.addLatency(latency)
	c.incBackend(backend)
}

// RecordError records a failed request.
func (c *Collector) RecordError() {
	c.totalErrors.Add(1)
}

// RecordRetry records a retry attempt.
func (c *Collector) RecordRetry() {
	c.totalRetries.Add(1)
}

func (c *Collector) addLatency(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.latencies = append(c.latencies, d)
	if len(c.latencies) > 1000 {
		c.latencies = c.latencies[len(c.latencies)-500:]
	}
}

func (c *Collector) incBackend(name string) {
	c.bcMu.Lock()
	if _, ok := c.backendCounts[name]; !ok {
		c.backendCounts[name] = &atomic.Int64{}
	}
	bc := c.backendCounts[name]
	c.bcMu.Unlock()
	bc.Add(1)
}

// Uptime returns seconds since start.
func (c *Collector) Uptime() float64 {
	return time.Since(c.startTime).Seconds()
}

// TotalRequests returns total request count.
func (c *Collector) TotalRequests() int64 {
	return c.totalRequests.Load()
}

// TotalErrors returns total error count.
func (c *Collector) TotalErrors() int64 {
	return c.totalErrors.Load()
}

// TotalRetries returns total retry count.
func (c *Collector) TotalRetries() int64 {
	return c.totalRetries.Load()
}

// LatencyPercentiles returns p50, p95, p99 in nanoseconds.
func (c *Collector) LatencyPercentiles() (p50, p95, p99 int64) {
	c.mu.Lock()
	lat := make([]time.Duration, len(c.latencies))
	copy(lat, c.latencies)
	c.mu.Unlock()

	if len(lat) == 0 {
		return 0, 0, 0
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	n := len(lat)
	p50idx := int(float64(n) * 0.5)
	p95idx := int(float64(n) * 0.95)
	p99idx := int(float64(n) * 0.99)
	if p50idx >= n {
		p50idx = n - 1
	}
	if p95idx >= n {
		p95idx = n - 1
	}
	if p99idx >= n {
		p99idx = n - 1
	}
	return int64(lat[p50idx]), int64(lat[p95idx]), int64(lat[p99idx])
}

// BackendCounts returns per-backend request counts.
func (c *Collector) BackendCounts() map[string]int64 {
	c.bcMu.RLock()
	defer c.bcMu.RUnlock()
	out := make(map[string]int64, len(c.backendCounts))
	for name, ac := range c.backendCounts {
		out[name] = ac.Load()
	}
	return out
}
