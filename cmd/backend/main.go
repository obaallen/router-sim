package main

import (
	"flag"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"time"
)

func main() {
	port := flag.Int("port", 9001, "port to listen on")
	name := flag.String("name", "backend-1", "backend name for response headers")
	failPct := flag.Int("failPct", 0, "percentage of requests to return 503 (0-100)")
	minDelayMs := flag.Int("minDelayMs", 0, "minimum simulated latency in ms")
	maxDelayMs := flag.Int("maxDelayMs", 100, "maximum simulated latency in ms")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	mux := http.NewServeMux()
	handler := &backendHandler{
		name:      *name,
		port:      *port,
		failPct:   *failPct,
		minDelay:  time.Duration(*minDelayMs) * time.Millisecond,
		maxDelay:  time.Duration(*maxDelayMs) * time.Millisecond,
	}
	mux.HandleFunc("/health", handler.health)
	mux.HandleFunc("/", handler.handle)

	addr := ":" + strconv.Itoa(*port)
	slog.Info("backend starting", "name", *name, "addr", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		slog.Error("backend failed", "err", err)
		os.Exit(1)
	}
}

type backendHandler struct {
	name     string
	port     int
	failPct  int
	minDelay time.Duration
	maxDelay time.Duration
}

func (h *backendHandler) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("X-Backend", h.name)
	w.Header().Set("X-Backend-Port", strconv.Itoa(h.port))
	w.WriteHeader(http.StatusOK)
}

func (h *backendHandler) handle(w http.ResponseWriter, r *http.Request) {
	delay := h.minDelay
	if h.maxDelay > h.minDelay {
		delay = h.minDelay + time.Duration(rand.Int63n(int64(h.maxDelay-h.minDelay)))
	}
	time.Sleep(delay)

	w.Header().Set("X-Backend", h.name)
	w.Header().Set("X-Backend-Port", strconv.Itoa(h.port))

	if h.failPct > 0 && rand.Intn(100) < h.failPct {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("503 Service Unavailable"))
		return
	}

	w.WriteHeader(http.StatusOK)
	body := fmt.Sprintf("backend=%s delay=%v\n", h.name, delay)
	w.Write([]byte(body))
}
