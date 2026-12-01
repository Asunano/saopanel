package config

// PanelTLS is the optional HTTPS listener of the panel itself. The HTTP
// listener is independent and is never disabled by this switch.
type PanelTLS struct {
	Enabled bool   `yaml:"enabled"`
	Listen  string `yaml:"listen"`
	// CertFile and KeyFile are an operator-supplied certificate pair. They
	// must both be set or both be empty; a half pair is a typo, not a mode.
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
	// SelfSigned controls the fallback when no external pair is configured.
	// A pointer keeps "absent" (the usable default) distinct from an explicit
	// false, which refuses to start rather than silently using a self-signed
	// certificate.
	SelfSigned *bool `yaml:"self_signed"`
}

// SelfSignedEnabled reports the effective certificate fallback. The default is
// true so enabling the listener without files still gives an HTTPS endpoint
// instead of a failed configuration.
func (p PanelTLS) SelfSignedEnabled() bool {
	return p.SelfSigned == nil || *p.SelfSigned
}
