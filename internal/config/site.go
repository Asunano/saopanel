package config

// Site is the nginx location set shared by both sides. Empty fields keep the
// documented defaults, so an existing agent.yaml keeps working.
type Site struct {
	// NginxBin is the executable to run. A bare name is resolved through PATH
	// at call time, which is what a package-installed nginx wants.
	NginxBin string `yaml:"nginx_bin"`
	// ConfDir is where the panel's rendered site files live.
	ConfDir string `yaml:"site_conf_dir"`
	// IncludePath is the single file the panel writes under /etc/nginx. The
	// agent refuses to replace a file it did not generate.
	IncludePath string `yaml:"include_path"`
	// WebRoot is the only tree a new site root may live under.
	WebRoot string `yaml:"web_root"`
	// LogDir is where a site's access/error logs go. Both sides must agree:
	// the panel renders the path into the file, the agent creates the dir.
	LogDir string `yaml:"log_dir"`
	// TrashDir is where a deleted site's configuration waits. It defaults to
	// a directory under the agent's own data directory, which is the only
	// tree the agent's unit grants for writing besides the web roots.
	TrashDir string `yaml:"site_trash_dir"`
	// HTTPPort and TLSPort are the deployment's site listeners. Production
	// keeps 80/443; an isolated test panel sets 5002/8443 here. They are
	// never written into the site row.
	HTTPPort int `yaml:"http_port"`
	TLSPort  int `yaml:"tls_port"`
	// CertDir and AcmeRoot are where certificates and HTTP-01 tokens live.
	// Production uses /var/lib/saopanel/certs and /var/lib/saopanel/acme.
	CertDir  string `yaml:"cert_dir"`
	AcmeRoot string `yaml:"acme_root"`
}
