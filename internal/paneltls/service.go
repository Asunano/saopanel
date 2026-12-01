package paneltls

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Service is the independent HTTPS listener. It starts only when enabled; the
// caller keeps serving HTTP regardless of Start's error.
type Service struct {
	mu       sync.RWMutex
	opts     Options
	status   Status
	server   *http.Server
	listener net.Listener
}

// New creates a service with a normalized listen address. It has no side
// effects and does not touch the certificate directory until Start.
func New(opts Options) *Service {
	opts.Listen = strings.TrimSpace(opts.Listen)
	if opts.Listen == "" {
		opts.Listen = DefaultListen
	}
	status := Status{Enabled: opts.Enabled}
	if opts.Enabled {
		status.Listen = opts.Listen
	}
	return &Service{opts: opts, status: status}
}

// SetListenerWrapper installs a listener wrapper before Start. The caller uses
// it to share the panel's connection budget across HTTP and HTTPS.
func (s *Service) SetListenerWrapper(fn func(net.Listener) net.Listener) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.opts.WrapListener = fn
	s.mu.Unlock()
}

// Status returns a copy safe to put in a JSON health response.
func (s *Service) Status() Status {
	if s == nil {
		return Status{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

// Start loads or creates the certificate and opens the HTTPS listener. It does
// not serve yet; the caller runs Serve in a supervised goroutine. Any error is
// recorded in Status and leaves the HTTP listener untouched.
func (s *Service) Start(ctx context.Context, handler http.Handler) error {
	if s == nil || !s.opts.Enabled {
		return nil
	}
	if handler == nil {
		err := errors.New("panel TLS handler is nil")
		s.fail(err)
		return err
	}

	mat, err := certificateFor(s.opts)
	if err != nil {
		s.fail(err)
		return err
	}
	ln, err := net.Listen("tcp", s.opts.Listen)
	if err != nil {
		err = fmt.Errorf("listen %s: %w", s.opts.Listen, err)
		s.fail(err)
		return err
	}
	if s.opts.WrapListener != nil {
		ln = s.opts.WrapListener(ln)
	}

	srv := &http.Server{
		Handler: handler,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{mat.cert},
		},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	s.mu.Lock()
	s.server = srv
	s.listener = ln
	s.status.Running = true
	s.status.Listen = s.opts.Listen
	s.status.CertSource = mat.source
	s.status.SelfSigned = mat.selfSigned
	s.status.CertFile = mat.certFile
	s.status.Warning = mat.warning
	s.status.Error = ""
	s.mu.Unlock()
	return nil
}

// Serve blocks until the HTTPS listener stops. A runtime failure is recorded
// in Status and returned; the caller must not shut down the HTTP server.
func (s *Service) Serve() error {
	s.mu.RLock()
	srv, ln := s.server, s.listener
	s.mu.RUnlock()
	if srv == nil || ln == nil {
		return nil
	}
	err := srv.ServeTLS(ln, "", "")
	if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
		s.fail(err)
	}
	return err
}

// Shutdown closes both the HTTP server state and a listener that was opened
// before Serve started. The raw listener close is also the rescue for a
// signal arriving between Start and Serve.
func (s *Service) Shutdown(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	srv, ln := s.server, s.listener
	s.mu.RUnlock()

	var errs []error
	if srv != nil {
		if err := srv.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if ln != nil {
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
	}

	s.mu.Lock()
	s.status.Running = false
	s.server = nil
	s.listener = nil
	s.mu.Unlock()
	return errors.Join(errs...)
}

func (s *Service) fail(err error) {
	s.mu.Lock()
	s.status.Running = false
	s.status.Error = err.Error()
	s.mu.Unlock()
}
