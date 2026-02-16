package router

import (
	"net/http"
	"strings"

	"router-sim/internal/backend"
)

// Config holds path-to-service and service-to-backend mappings.
type Config struct {
	// PathPrefix maps URL path prefixes to service names.
	// Longest match wins. e.g. "/payments/charge" matches "/payments".
	PathPrefix map[string]string
	// ServiceBackends maps service names to backend names.
	ServiceBackends map[string][]string
}

// ResolvedPool holds the selected backend pool and how it was chosen.
type ResolvedPool struct {
	Pool  *backend.Pool
	Reason string
}

// ResolvePool selects the pool for a request based on X-Target or path.
func (c *Config) ResolvePool(r *http.Request, fullPool *backend.Pool) *ResolvedPool {
	target := r.Header.Get("X-Target")
	if target != "" {
		// X-Target as backend name (specific instance)
		if b := fullPool.ByName(target); b != nil {
			return &ResolvedPool{Pool: fullPool.SubPool([]string{target}), Reason: "x-target"}
		}
		// X-Target as service name
		if names, ok := c.ServiceBackends[target]; ok {
			return &ResolvedPool{Pool: fullPool.SubPool(names), Reason: "x-target"}
		}
	}

	// Path-based: longest matching prefix
	path := r.URL.Path
	var bestPrefix, bestService string
	for prefix, service := range c.PathPrefix {
		if strings.HasPrefix(path, prefix) && len(prefix) > len(bestPrefix) {
			bestPrefix = prefix
			bestService = service
		}
	}
	if bestService != "" {
		if names, ok := c.ServiceBackends[bestService]; ok {
			return &ResolvedPool{Pool: fullPool.SubPool(names), Reason: "path-prefix"}
		}
	}

	// Default: use full pool
	return &ResolvedPool{Pool: fullPool, Reason: "default"}
}
