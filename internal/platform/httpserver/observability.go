package httpserver

import (
	"fmt"
	"net/http"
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
