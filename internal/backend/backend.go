package backend

import (
	"sync"
	"sync/atomic"
)

// Backend represents a single backend server with health tracking.
type Backend struct {
	Name   string
	URL    string

	healthy          atomic.Bool
	consecutiveFails atomic.Int32
	inflight         atomic.Int32
}

// New creates a backend with the given name and URL.
func New(name, url string) *Backend {
	b := &Backend{Name: name, URL: url}
	b.healthy.Store(true)
	return b
}

func (b *Backend) IsHealthy() bool   { return b.healthy.Load() }
func (b *Backend) SetHealthy(v bool) { b.healthy.Store(v) }

func (b *Backend) ConsecutiveFailures() int32   { return b.consecutiveFails.Load() }
func (b *Backend) AddConsecutiveFailure() int32 { return b.consecutiveFails.Add(1) }
func (b *Backend) ResetConsecutiveFailures()    { b.consecutiveFails.Store(0) }

func (b *Backend) IncInflight() int32 { return b.inflight.Add(1) }
func (b *Backend) DecInflight() int32 { return b.inflight.Add(-1) }
func (b *Backend) Inflight() int32    { return b.inflight.Load() }

// Pool manages multiple backends with round-robin and health.
type Pool struct {
	backends []*Backend
	mu       sync.RWMutex
	rrIndex  uint32
}

// NewPool creates a pool with the given backends.
func NewPool(backends []*Backend) *Pool {
	return &Pool{backends: backends}
}

// GetHealthy returns all healthy backends.
func (p *Pool) GetHealthy() []*Backend {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var out []*Backend
	for _, b := range p.backends {
		if b.IsHealthy() {
			out = append(out, b)
		}
	}
	return out
}

// RoundRobin returns the next backend in round-robin order from healthy backends.
func (p *Pool) RoundRobin() *Backend {
	healthy := p.GetHealthy()
	if len(healthy) == 0 {
		return nil
	}
	idx := atomic.AddUint32(&p.rrIndex, 1)
	return healthy[idx%uint32(len(healthy))]
}

// ByName returns a backend by name, or nil if not found.
func (p *Pool) ByName(name string) *Backend {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, b := range p.backends {
		if b.Name == name {
			return b
		}
	}
	return nil
}

// All returns all backends.
func (p *Pool) All() []*Backend {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]*Backend, len(p.backends))
	copy(out, p.backends)
	return out
}

// SubPool returns a new Pool containing only backends whose names are in the given list.
// Backends are shared (same pointers), so health state propagates.
func (p *Pool) SubPool(names []string) *Pool {
	nameSet := make(map[string]bool)
	for _, n := range names {
		nameSet[n] = true
	}
	p.mu.RLock()
	var filtered []*Backend
	for _, b := range p.backends {
		if nameSet[b.Name] {
			filtered = append(filtered, b)
		}
	}
	p.mu.RUnlock()
	return NewPool(filtered)
}
