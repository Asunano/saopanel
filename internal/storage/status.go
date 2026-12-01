package storage

// Status is the secret-free projection used by CLI and the future settings
// endpoint. It must never include access keys, passwords or signed URLs.
type Status struct {
	Provider     string `json:"provider"`
	Enabled      bool   `json:"enabled"`
	Configured   bool   `json:"configured"`
	Bucket       string `json:"bucket,omitempty"`
	Remote       string `json:"remote,omitempty"`
	Prefix       string `json:"prefix,omitempty"`
	EndpointHost string `json:"endpoint_host,omitempty"`
	AutoUpload   bool   `json:"auto_upload"`
	Retention    int    `json:"retention_days"`
	Keep         int    `json:"keep,omitempty"`
	MaxBytes     int64  `json:"max_bytes"`
}

// Status summarizes a config without exposing credentials.
func (c Config) Status() Status {
	out := Status{
		Provider: c.provider(), Enabled: c.Enabled,
		Prefix: c.Prefix(), AutoUpload: c.AutoUpload,
		Retention: c.RetentionDays, Keep: c.Keep, MaxBytes: c.maxBytes(),
	}
	if err := c.Validate(); err == nil && c.Enabled {
		out.Configured = true
	}
	switch c.provider() {
	case "s3":
		out.Bucket = c.S3.Bucket
		if u, err := parseEndpoint(c.S3.Endpoint); err == nil {
			out.EndpointHost = u.Host
		}
	case "webdav":
		if u, err := parseEndpoint(c.WebDAV.BaseURL); err == nil {
			out.EndpointHost = u.Host
		}
	case "rclone":
		out.Remote = c.Rclone.Remote
		if u, err := parseRcloneURL(c.Rclone.RCURL); err == nil {
			out.EndpointHost = u.Host
		}
	}
	return out
}
