package main

import (
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// writeLimiter is a small fixed-window limiter for state-changing API calls,
// keyed by client IP. It is in-memory, which suits PartiGo's single-process
// SQLite deployment.
type writeLimiter struct {
	mu         sync.Mutex
	limit      int
	window     time.Duration
	trustProxy bool
	now        func() time.Time
	hits       map[string]*windowCount
	lastSweep  time.Time
}

type windowCount struct {
	start time.Time
	n     int
}

func newWriteLimiter(limit int, window time.Duration) *writeLimiter {
	return &writeLimiter{
		limit:  limit,
		window: window,
		// Only trust X-Forwarded-For when explicitly told a proxy sets it;
		// otherwise any client could pick its own key.
		trustProxy: os.Getenv("PARTIGO_TRUST_PROXY") == "1",
		now:        time.Now,
		hits:       map[string]*windowCount{},
	}
}

func (l *writeLimiter) clientIP(r *http.Request) string {
	if l.trustProxy {
		// Use the right-most entry: it is the one the trusted proxy appended.
		// Everything to its left is copied from the client and can be forged.
		xff := r.Header.Values("X-Forwarded-For")
		for i := len(xff) - 1; i >= 0; i-- {
			parts := strings.Split(xff[i], ",")
			for j := len(parts) - 1; j >= 0; j-- {
				if ip := strings.TrimSpace(parts[j]); ip != "" {
					return ip
				}
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (l *writeLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastSweep) > l.window {
		for k, c := range l.hits {
			if now.Sub(c.start) >= l.window {
				delete(l.hits, k)
			}
		}
		l.lastSweep = now
	}
	c, ok := l.hits[key]
	if !ok || now.Sub(c.start) >= l.window {
		l.hits[key] = &windowCount{start: now, n: 1}
		return true
	}
	if c.n >= l.limit {
		return false
	}
	c.n++
	return true
}

// middleware limits non-GET requests under /api/; pages and reads are not limited.
func (l *writeLimiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && strings.HasPrefix(r.URL.Path, "/api/") {
			if !l.allow(l.clientIP(r)) {
				w.Header().Set("Retry-After", "60")
				writeErr(w, http.StatusTooManyRequests, "too many requests, try again in a minute")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
