package httpserver

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// metrics exposes a deliberately small Prometheus-compatible surface without
// adding a runtime dependency. A reverse proxy or monitoring platform can
// scrape this endpoint and alert on process availability while the application
// remains a single binary.
func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	uptime := time.Since(s.startedAt).Seconds()
	if s.startedAt.IsZero() {
		uptime = 0
	}
	fmt.Fprintf(w, "# HELP paperly_http_requests_total Total HTTP requests handled by this process.\n")
	fmt.Fprintf(w, "# TYPE paperly_http_requests_total counter\n")
	fmt.Fprintf(w, "paperly_http_requests_total %d\n", s.requestCount.Load())
	fmt.Fprintf(w, "# HELP paperly_process_uptime_seconds Process uptime in seconds.\n")
	fmt.Fprintf(w, "# TYPE paperly_process_uptime_seconds gauge\n")
	fmt.Fprintf(w, "paperly_process_uptime_seconds %.0f\n", uptime)
}

// loggedResponse remembers how a request ended, so the log can say so. For a
// failure it also keeps the message that the visitor saw.
type loggedResponse struct {
	http.ResponseWriter
	status  int
	reason  string
	started bool
}

func (l *loggedResponse) WriteHeader(status int) {
	if !l.started {
		l.status, l.started = status, status >= 200
	}
	l.ResponseWriter.WriteHeader(status)
}

func (l *loggedResponse) Write(b []byte) (int, error) {
	l.started = true
	if l.status >= 500 && l.reason == "" {
		l.reason = strings.TrimSpace(string(b[:min(len(b), 200)]))
	}
	return l.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real response.
func (l *loggedResponse) Unwrap() http.ResponseWriter { return l.ResponseWriter }

// withoutLog is the real response. http.MaxBytesReader needs it to close the
// connection after a request that is too large.
func withoutLog(w http.ResponseWriter) http.ResponseWriter {
	if l, ok := w.(*loggedResponse); ok {
		return l.ResponseWriter
	}
	return w
}
