// Command test-server is an in-memory mock of the Greenhouse Harvest API. It serves
// both the v1 API (Basic auth with a legacy API key) and the v3 API (OAuth2 client
// credentials with cursor pagination), plus the /token endpoint v3 clients use when
// pointed at a base URL override.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

const (
	port = "9191"

	defaultRateLimit  = 40
	defaultRateWindow = 60 * time.Second

	contentTypeHeader = "Content-Type"
	contentTypeJSON   = "application/json; charset=utf-8"
)

// rateLimiter is a fixed-window limiter shared by every API route.
type rateLimiter struct {
	mu          sync.Mutex
	limit       int
	window      time.Duration
	remaining   int
	windowStart time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, remaining: limit, windowStart: time.Now()}
}

// allow sets the X-RateLimit headers and reports whether the request may proceed.
// When it may not, it has already written the 429 response.
func (l *rateLimiter) allow(w http.ResponseWriter) bool {
	l.mu.Lock()
	now := time.Now()
	if now.Sub(l.windowStart) >= l.window {
		l.remaining = l.limit
		l.windowStart = now
	}
	reset := l.windowStart.Add(l.window)
	limited := l.remaining <= 0
	if !limited {
		l.remaining--
	}
	remaining := l.remaining
	l.mu.Unlock()

	h := w.Header()
	h.Set("X-RateLimit-Limit", strconv.Itoa(l.limit))
	h.Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
	h.Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
	if limited {
		retryAfter := int(time.Until(reset).Seconds()) + 1
		h.Set("Retry-After", strconv.Itoa(retryAfter))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"message": "Too Many Requests", "errors": []any{}})
		log.Printf("rate limit exceeded, resets in %ds", retryAfter)
		return false
	}
	return true
}

func (l *rateLimiter) wrap(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(w) {
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		log.Printf("marshal response: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set(contentTypeHeader, contentTypeJSON)
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		log.Printf("write response: %v", err)
	}
}

func envOrDefault(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func main() {
	if err := run(); err != nil {
		log.Printf("Could not start server: %s\n", err)
		os.Exit(1)
	}
}

func run() error {
	limitDefault, err := strconv.Atoi(envOrDefault("MOCK_RATE_LIMIT", strconv.Itoa(defaultRateLimit)))
	if err != nil {
		return fmt.Errorf("invalid MOCK_RATE_LIMIT: %w", err)
	}
	windowDefault, err := time.ParseDuration(envOrDefault("MOCK_RATE_WINDOW", defaultRateWindow.String()))
	if err != nil {
		return fmt.Errorf("invalid MOCK_RATE_WINDOW: %w", err)
	}
	seedDefault, err := strconv.ParseInt(envOrDefault("MOCK_SEED", strconv.FormatInt(time.Now().UnixNano(), 10)), 10, 64)
	if err != nil {
		return fmt.Errorf("invalid MOCK_SEED: %w", err)
	}

	rateLimit := flag.Int("rate-limit", limitDefault, "requests allowed per rate window (env MOCK_RATE_LIMIT)")
	rateWindow := flag.Duration("rate-window", windowDefault, "length of the rate limit window (env MOCK_RATE_WINDOW)")
	seed := flag.Int64("seed", seedDefault, "seed for the generated mock data (env MOCK_SEED)")
	flag.Parse()
	if *rateLimit < 1 || *rateWindow <= 0 {
		return errors.New("rate-limit must be at least 1 and rate-window positive")
	}

	st := newStore(*seed)
	srv := &server{
		store:  st,
		tokens: newTokenStore(),
		creds: credentials{
			apiKey:       envOrDefault("MOCK_API_KEY", defaultAPIKey),
			clientID:     envOrDefault("MOCK_CLIENT_ID", defaultClientID),
			clientSecret: envOrDefault("MOCK_CLIENT_SECRET", defaultClientSecret),
		},
	}
	limiter := newRateLimiter(*rateLimit, *rateWindow)

	mux := http.NewServeMux()
	srv.registerV3(mux, limiter)
	srv.registerV1(mux, limiter)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]any{"message": "Resource not found", "errors": []any{}})
	})

	log.Printf("Greenhouse Harvest mock (v1 + v3) listening on port %s; seed=%d rate-limit=%d per %s; api key %q, client id %q",
		port, *seed, *rateLimit, *rateWindow, srv.creds.apiKey, srv.creds.clientID)

	server := &http.Server{
		Addr:         ":" + port,
		Handler:      logRequests(mux),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}
	return server.ListenAndServe()
}

// Default credentials the mock accepts; anything else gets a 401, so CI can check
// that the connector rejects bad credentials. Override with MOCK_API_KEY,
// MOCK_CLIENT_ID and MOCK_CLIENT_SECRET.
const (
	defaultAPIKey       = "test-api-key"
	defaultClientID     = "test-client-id"
	defaultClientSecret = "test-client-secret"
)

// credentials are the only API key and OAuth client the mock accepts.
type credentials struct {
	apiKey       string
	clientID     string
	clientSecret string
}

// server bundles the state the handlers share.
type server struct {
	store  *store
	tokens *tokenStore
	creds  credentials
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Printf("%q %q -> %d", r.Method, r.URL.RequestURI(), rec.status) //nolint:gosec // %q escapes control characters, so request data cannot forge log lines
	})
}
