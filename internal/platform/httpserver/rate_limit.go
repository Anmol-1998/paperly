package httpserver

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

type attemptLimiter struct {
	mu      sync.Mutex
	started time.Time
	counts  map[string]int
}

func (l *attemptLimiter) allow(key string, limit int, window time.Duration) (bool, time.Duration) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.started.IsZero() || now.Sub(l.started) >= window {
		l.started = now
		l.counts = make(map[string]int)
	}
	if l.counts == nil {
		l.counts = make(map[string]int)
	}
	if l.counts[key] >= limit {
		return false, window - now.Sub(l.started)
	}
	l.counts[key]++
	return true, 0
}

func (s *Server) allowAuthAttempt(w http.ResponseWriter, r *http.Request, action string, limit int) bool {
	key := action + ":unknown"
	if ip := s.clientIP(r); ip != nil {
		key = action + ":" + ip.String()
	}
	ok, retryAfter := s.authLimiter.allow(key, limit, 15*time.Minute)
	if ok {
		return true
	}
	seconds := int(retryAfter.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	http.Error(w, "Too many attempts. Try again later.", http.StatusTooManyRequests)
	return false
}
