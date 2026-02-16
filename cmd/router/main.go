package main

import (
	"bytes"
	"context"
	"encoding/json"
	"expvar"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"router-sim/internal/backend"
	"router-sim/internal/metrics"
	"router-sim/internal/router"
)

var (
	preconfiguredBackends = []struct{ name, url string }{
		{"backend-1", "http://127.0.0.1:9001"},
		{"backend-2", "http://127.0.0.1:9002"},
		{"backend-3", "http://127.0.0.1:9003"},
	}
	// Path prefixes map to services; services map to backends.
	pathConfig = &router.Config{
		PathPrefix: map[string]string{
			"/payments":  "payments",
			"/inventory": "inventory",
			"/search":    "search",
		},
		ServiceBackends: map[string][]string{
			"payments":  {"backend-1"},
			"inventory": {"backend-2"},
			"search":    {"backend-3"},
		},
	}
)

func main() {
	listen := flag.String("listen", ":8080", "address to listen on")
	timeoutMs := flag.Int("timeoutMs", 800, "upstream request timeout in ms")
	retries := flag.Int("retries", 1, "number of retries on failure")
	failLimit := flag.Int("failLimit", 3, "consecutive failures before marking backend unhealthy")
	healthMs := flag.Int("healthMs", 1000, "health check interval in ms")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	backends := make([]*backend.Backend, 0, len(preconfiguredBackends))
	for _, b := range preconfiguredBackends {
		backends = append(backends, backend.New(b.name, b.url))
	}
	pool := backend.NewPool(backends)

	routeChain := router.Chain(
		router.HeaderTargetHandler(),
		router.TenantHashHandler(),
		router.RoundRobinHandler(),
	)

	timeout := time.Duration(*timeoutMs) * time.Millisecond
	client := &http.Client{
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
		},
		// No client-level timeout; we use request context for each call
	}

	collector := metrics.NewCollector()
	expvar.Publish("router", expvar.Func(func() interface{} {
		return map[string]interface{}{
			"total_requests": collector.TotalRequests(),
			"total_errors":   collector.TotalErrors(),
			"total_retries":  collector.TotalRetries(),
		}
	}))

	srv := &routerServer{
		pool:       pool,
		config:     pathConfig,
		routeChain: routeChain,
		client:     client,
		timeout:    timeout,
		retries:    *retries,
		failLimit:  *failLimit,
		healthMs:   time.Duration(*healthMs) * time.Millisecond,
		metrics:    collector,
	}

	go srv.healthLoop()

	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", srv.handleMetrics)
	mux.HandleFunc("/backends", srv.handleBackends)
	mux.Handle("/debug/vars", expvar.Handler())
	mux.HandleFunc("/", srv.handleProxy)

	slog.Info("router starting", "listen", *listen)
	if err := http.ListenAndServe(*listen, mux); err != nil {
		slog.Error("router failed", "err", err)
		os.Exit(1)
	}
}

type routerServer struct {
	pool       *backend.Pool
	config     *router.Config
	routeChain func(*http.Request, *backend.Pool) *router.RouteDecision
	client     *http.Client
	timeout    time.Duration
	retries    int
	failLimit  int
	healthMs   time.Duration
	metrics    *metrics.Collector
}

func (s *routerServer) handleProxy(w http.ResponseWriter, r *http.Request) {
	reqID := r.Header.Get("X-Request-Id")
	if reqID == "" {
		reqID = generateRequestID()
	}
	r.Header.Set("X-Request-Id", reqID)

	resolved := s.config.ResolvePool(r, s.pool)
	decision := s.routeChain(r, resolved.Pool)
	if decision == nil {
		slog.Warn("no healthy backend", "request_id", reqID, "method", r.Method, "path", r.URL.Path)
		s.metrics.RecordError()
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("503 No healthy backend"))
		return
	}

	b := decision.Backend
	b.IncInflight()
	defer b.DecInflight()

	var bodyReader io.Reader = r.Body
	var bodyBuf *bytes.Reader
	if r.Body != nil {
		buf, _ := io.ReadAll(r.Body)
		r.Body.Close()
		bodyBuf = bytes.NewReader(buf)
		bodyReader = bodyBuf
	}

	start := time.Now()
	var lastErr error
	var lastResp *http.Response
	for attempt := 0; attempt <= s.retries; attempt++ {
		if attempt > 0 {
			s.metrics.RecordRetry()
			if bodyBuf != nil {
				bodyBuf.Seek(0, io.SeekStart)
			}
		}
		resp, err := s.doProxy(r, b, bodyReader)
		if err != nil {
			lastErr = err
			b.AddConsecutiveFailure()
			if b.ConsecutiveFailures() >= int32(s.failLimit) {
				b.SetHealthy(false)
				slog.Info("backend marked unhealthy", "backend", b.Name, "consecutive_failures", b.ConsecutiveFailures())
			}
			continue
		}
		if resp.StatusCode >= 500 {
			lastResp = resp
			b.AddConsecutiveFailure()
			if b.ConsecutiveFailures() >= int32(s.failLimit) {
				b.SetHealthy(false)
				slog.Info("backend marked unhealthy", "backend", b.Name, "consecutive_failures", b.ConsecutiveFailures())
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			continue
		}
		b.ResetConsecutiveFailures()
		latency := time.Since(start)
		s.metrics.RecordRequest(b.Name, latency)
		reason := combineReason(resolved.Reason, decision.Reason)
		s.copyResponse(w, resp, b.Name, reason, reqID)
		slog.Info("routed",
			"request_id", reqID, "method", r.Method, "path", r.URL.Path,
			"backend", b.Name, "reason", reason, "latency_ms", latency.Milliseconds(),
			"status", resp.StatusCode)
		return
	}

	b.AddConsecutiveFailure()
	if b.ConsecutiveFailures() >= int32(s.failLimit) {
		b.SetHealthy(false)
		slog.Info("backend marked unhealthy", "backend", b.Name, "consecutive_failures", b.ConsecutiveFailures())
	}
	s.metrics.RecordError()
	latency := time.Since(start)
	reason := combineReason(resolved.Reason, decision.Reason)
	slog.Warn("proxy failed",
		"request_id", reqID, "method", r.Method, "path", r.URL.Path,
		"backend", b.Name, "reason", reason, "latency_ms", latency.Milliseconds(),
		"err", lastErr)
	if lastResp != nil {
		w.WriteHeader(lastResp.StatusCode)
		io.Copy(w, lastResp.Body)
		lastResp.Body.Close()
	} else {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte("502 Bad Gateway"))
	}
}

func (s *routerServer) doProxy(r *http.Request, b *backend.Backend, body io.Reader) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()

	url := b.URL + r.URL.Path
	if r.URL.RawQuery != "" {
		url += "?" + r.URL.RawQuery
	}

	req, err := http.NewRequestWithContext(ctx, r.Method, url, body)
	if err != nil {
		return nil, err
	}
	for k, v := range r.Header {
		for _, vv := range v {
			req.Header.Add(k, vv)
		}
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (s *routerServer) copyResponse(w http.ResponseWriter, resp *http.Response, upstream, reason, reqID string) {
	for k, v := range resp.Header {
		for _, vv := range v {
			w.Header().Add(k, vv)
		}
	}
	w.Header().Set("X-Upstream", upstream)
	w.Header().Set("X-Request-Id", reqID)
	w.Header().Set("X-Routed-By", "router-sim")
	w.Header().Set("X-Route-Reason", reason)
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
	resp.Body.Close()
}

func (s *routerServer) handleMetrics(w http.ResponseWriter, r *http.Request) {
	p50, p95, p99 := s.metrics.LatencyPercentiles()
	out := map[string]interface{}{
		"uptime":          s.metrics.Uptime(),
		"total_requests":  s.metrics.TotalRequests(),
		"total_errors":    s.metrics.TotalErrors(),
		"total_retries":   s.metrics.TotalRetries(),
		"latency_p50_ns":  p50,
		"latency_p95_ns":  p95,
		"latency_p99_ns":  p99,
		"backend_counts":  s.metrics.BackendCounts(),
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *routerServer) handleBackends(w http.ResponseWriter, r *http.Request) {
	backends := s.pool.All()
	out := make([]map[string]interface{}, 0, len(backends))
	for _, b := range backends {
		out = append(out, map[string]interface{}{
			"name":                 b.Name,
			"url":                  b.URL,
			"healthy":              b.IsHealthy(),
			"inflight":             b.Inflight(),
			"consecutive_failures": b.ConsecutiveFailures(),
		})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *routerServer) healthLoop() {
	ticker := time.NewTicker(s.healthMs)
	defer ticker.Stop()
	for range ticker.C {
		for _, b := range s.pool.All() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, b.URL+"/health", nil)
			resp, err := s.client.Do(req)
			cancel()
			if err != nil || resp == nil || resp.StatusCode != 200 {
				if b.IsHealthy() {
					b.SetHealthy(false)
					slog.Info("backend unhealthy (health check)", "backend", b.Name)
				}
				if resp != nil && resp.Body != nil {
					resp.Body.Close()
				}
				continue
			}
			resp.Body.Close()
			if !b.IsHealthy() {
				b.SetHealthy(true)
				b.ResetConsecutiveFailures()
				slog.Info("backend recovered", "backend", b.Name)
			}
		}
	}
}

func generateRequestID() string {
	return strconv.FormatUint(atomic.AddUint64(&reqIDCounter, 1), 36) + "-" + strconv.FormatInt(time.Now().UnixNano()&0xffffff, 36)
}

var reqIDCounter uint64

func combineReason(poolReason, chainReason string) string {
	if poolReason == chainReason {
		return chainReason
	}
	return poolReason + "+" + chainReason
}
