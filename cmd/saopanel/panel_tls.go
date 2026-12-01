package main

import (
	"context"
	"errors"
	"net/http"

	"saopanel/internal/api"
	"saopanel/internal/config"
	"saopanel/internal/core/rt"
	"saopanel/internal/paneltls"
	"saopanel/internal/paths"
)

// newPanelTLS resolves the optional listener without touching the filesystem.
// Start is called only after the HTTP listener is already bound.
func newPanelTLS(cfg config.Config) *paneltls.Service {
	return paneltls.New(paneltls.Options{
		Enabled:    cfg.PanelTLS.Enabled,
		Listen:     cfg.PanelTLS.Listen,
		CertFile:   cfg.PanelTLS.CertFile,
		KeyFile:    cfg.PanelTLS.KeyFile,
		SelfSigned: cfg.PanelTLS.SelfSignedEnabled(),
		CertDir:    paths.Certs(),
	})
}

func (b *boot) panelTLSStatus() api.PanelTLSStatus {
	if b.panelTLS == nil {
		return api.PanelTLSStatus{}
	}
	st := b.panelTLS.Status()
	return api.PanelTLSStatus{
		Enabled:    st.Enabled,
		Running:    st.Running,
		Listen:     st.Listen,
		CertSource: st.CertSource,
		SelfSigned: st.SelfSigned,
		CertFile:   st.CertFile,
		Warning:    st.Warning,
		Error:      st.Error,
	}
}

// startPanelTLS is deliberately best-effort. The HTTP listener is already
// serving; a bad certificate or occupied port is visible in the log and in
// /api/health, but it must not lock the operator out.
func (b *boot) startPanelTLS(ctx context.Context, handler http.Handler) {
	if b.panelTLS == nil {
		return
	}
	if err := b.panelTLS.Start(ctx, handler); err != nil {
		b.logger.Warn("panel HTTPS unavailable; HTTP remains available",
			"listen", b.cfg.PanelTLS.Listen, "err", err)
		return
	}
	st := b.panelTLS.Status()
	if !st.Running {
		return
	}
	b.logger.Info("panel HTTPS listening",
		"listen", st.Listen, "cert_source", st.CertSource, "self_signed", st.SelfSigned)
	rt.Go("panel.https", func(context.Context) {
		if err := b.panelTLS.Serve(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			b.logger.Error("panel HTTPS stopped; HTTP remains available", "err", err)
		}
	})
}

func (b *boot) shutdownPanelTLS(ctx context.Context, srv *http.Server) error {
	var errs []error
	if srv != nil {
		if err := srv.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if b.panelTLS != nil {
		if err := b.panelTLS.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
