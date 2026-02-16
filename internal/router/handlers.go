package router

import (
	"hash/fnv"
	"net/http"
	"router-sim/internal/backend"
)

// RouteDecision holds the chosen backend and reason.
type RouteDecision struct {
	Backend *backend.Backend
	Reason  string
}

// RouteHandler is a function that can handle routing or pass to next.
// Returns (backend, reason, true) if it made a decision, or (nil, "", false) to continue.
type RouteHandler func(r *http.Request, pool *backend.Pool) (*backend.Backend, string, bool)

// HeaderTargetHandler routes based on X-Target header.
func HeaderTargetHandler() RouteHandler {
	return func(r *http.Request, pool *backend.Pool) (*backend.Backend, string, bool) {
		target := r.Header.Get("X-Target")
		if target == "" {
			return nil, "", false
		}
		b := pool.ByName(target)
		if b == nil {
			return nil, "", false
		}
		if !b.IsHealthy() {
			return nil, "", false
		}
		return b, "x-target", true
	}
}

// TenantHashHandler routes based on X-Tenant header using FNV hash.
func TenantHashHandler() RouteHandler {
	return func(r *http.Request, pool *backend.Pool) (*backend.Backend, string, bool) {
		tenant := r.Header.Get("X-Tenant")
		if tenant == "" {
			return nil, "", false
		}
		healthy := pool.GetHealthy()
		if len(healthy) == 0 {
			return nil, "", false
		}
		h := fnv.New32a()
		h.Write([]byte(tenant))
		idx := h.Sum32() % uint32(len(healthy))
		return healthy[idx], "tenant-hash", true
	}
}

// RoundRobinHandler falls back to round-robin across healthy backends.
func RoundRobinHandler() RouteHandler {
	return func(r *http.Request, pool *backend.Pool) (*backend.Backend, string, bool) {
		b := pool.RoundRobin()
		if b == nil {
			return nil, "", false
		}
		return b, "round-robin", true
	}
}

// Chain runs handlers in order and returns the first handled decision.
func Chain(handlers ...RouteHandler) func(*http.Request, *backend.Pool) *RouteDecision {
	return func(r *http.Request, pool *backend.Pool) *RouteDecision {
		for _, h := range handlers {
			if b, reason, ok := h(r, pool); ok {
				return &RouteDecision{Backend: b, Reason: reason}
			}
		}
		return nil
	}
}
