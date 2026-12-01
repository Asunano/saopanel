package api

import (
	"bufio"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// statusRecorder captures the status code for access logs without buffering.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

// Hijack lets the WebSocket upgrade take the connection over. Without it the
// /agent route would fail with "response does not implement http.Hijacker".
func (s *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := s.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("response writer does not support hijacking")
	}
	s.status = http.StatusSwitchingProtocols
	return h.Hijack()
}

// Unwrap lets http.ResponseController reach SetWriteDeadline through the
// recorder; without it every SSE write would report "not supported".
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Flush lets SSE handlers stream through the recorder.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// requestLogger never writes the entrance segment: a log that contains the
// door is the leak the door exists to prevent (06 §3.2.1). The segment becomes
// "/***", so a reader still sees that an entrance request happened.
func requestLogger(logger *slog.Logger, g Entrance) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)
			logger.Info("http",
				"method", r.Method,
				"path", scrubEntrance(r.URL.Path, g),
				"status", rec.status,
				"bytes", rec.bytes,
				"dur_ms", time.Since(start).Milliseconds(),
			)
		})
	}
}

// scrubEntrance replaces the entrance segment with ***. Only a whole segment
// matches, so an unrelated path that happens to contain the same letters is
// logged unchanged.
func scrubEntrance(p string, g Entrance) string {
	if g == nil {
		return p
	}
	path := g.Path()
	if path == "" {
		return p
	}
	if p == "/"+path || p == "/"+path+"/" {
		return "/***"
	}
	if strings.HasPrefix(p, "/"+path+"/") {
		return "/***" + strings.TrimPrefix(p, "/"+path)
	}
	return p
}

// csp is 01 §3.3's `default-src 'self'` with the two relaxations the UI
// framework needs and nothing else:
//   - style-src 'unsafe-inline': Vue binds style attributes (progress width,
//     z-index) and Arco computes a few per instance; the stylesheet itself is
//     bundled and served from 'self';
//   - img-src data:: inline SVG favicons and CSS backgrounds.
//
// No external origin appears anywhere: no CDN, no font host, no analytics.
const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; font-src 'self'; connect-src 'self'; " +
	"base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// securityHeaders applies the baseline from 01 §3.3.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// phpMyAdmin sets its own CSP (including inline scripts/eval) on the
		// HTML it renders. Adding the panel's CSP here would intersect the two
		// policies and break the app, so the proxy path owns its response
		// headers. It is still same-origin and behind requireAuth.
		if isPHPMyAdminPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		h.Set("Content-Security-Policy", csp)
		next.ServeHTTP(w, r)
	})
}

// trackActivity records the last real request. Health probes are excluded on
// purpose: 01 §1.2 row 9 releases the heap after ten idle minutes, and an
// uptime checker pinging /api/health every minute is not user activity.
func trackActivity(last *atomic.Int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/health" {
				last.Store(time.Now().UnixNano())
			}
			next.ServeHTTP(w, r)
		})
	}
}
