package agentcore

// The wire shapes of the site surface: what the panel sends and what the agent
// answers. They live apart from the operations so the handlers stay under the
// file budget, and because they are the part the panel's client mirrors.

// SiteReadResult is the answer to site.read.
type SiteReadResult struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
	Msg  string `json:"msg,omitempty"`
	Dump string `json:"dump,omitempty"`
	Bin  string `json:"bin,omitempty"`
}

// SiteApplyRequest is one rendered file plus the root it needs.
type SiteApplyRequest struct {
	ID   string `json:"id"`
	Conf string `json:"conf"`
	Root string `json:"root,omitempty"`
}

// SiteApplyResult is the answer to site.apply and site.delete.
type SiteApplyResult struct {
	OK         bool   `json:"ok"`
	Code       string `json:"code,omitempty"`
	Msg        string `json:"msg,omitempty"`
	ConfigPath string `json:"config_path,omitempty"`
	Backup     string `json:"backup,omitempty"`
	Restored   bool   `json:"restored,omitempty"`
	Output     string `json:"output,omitempty"`
}
