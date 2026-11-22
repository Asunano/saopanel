package site

// The daily renewal sweep. It is a loop outside the request path: a panel
// that renewed while the operator was waiting on a page would turn an ACME
// delay into a broken UI, and a failed renewal must not change the site row.

import (
	"context"
	"time"

	"saopanel/internal/core/rt"
)

// certRenewWindow is the documented 30-day window.
const certRenewWindow = 30 * 24 * time.Hour

const certRenewEvery = 24 * time.Hour

func (m *Module) startCertRenewal(ctx context.Context) {
	if m.deps.Certificates == nil || m.deps.AcmeEmail == "" {
		return
	}
	rt.Go("site.cert.renew", func(ctx context.Context) {
		m.certRenewLoop(ctx)
	})
}

func (m *Module) certRenewLoop(ctx context.Context) {
	// One pass at startup, then daily. The pass is cheap (one indexed table
	// read) and catches the panel that was off through the window.
	m.renewDueCertificates(ctx)
	ticker := time.NewTicker(certRenewEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.renewDueCertificates(ctx)
		}
	}
}

func (m *Module) renewDueCertificates(ctx context.Context) {
	cs, err := m.certificates()
	if err != nil {
		return
	}
	list, err := cs.ListCertificates(ctx)
	if err != nil {
		m.log().Warn("site.cert.renew.list", "err", err)
		return
	}
	now := time.Now().UTC()
	for _, c := range list {
		if c.NotAfter.IsZero() || !c.DueForRenewal(now, certRenewWindow) {
			continue
		}
		if _, err := m.RenewCertificate(ctx, c.SiteID, "system", "site.ssl.renew"); err != nil {
			m.log().Warn("site.cert.renew.failed", "id", c.SiteID, "err", err)
			continue
		}
		m.log().Info("site.cert.renewed", "id", c.SiteID)
	}
}
