package agentapi

// SiteList is the payload of GET /v1/sites. Items is always an array (never
// null) and sorted by id, so two agents cannot disagree about order. P3a has no
// pagination: the node holds a few hundred sites at most, so every call returns
// the whole list and HasMore is always false. next_cursor is omitted rather
// than sent as null, which the SiteList schema allows (§6.2 makes it optional).
//
// WebRoot and ConfDir are the node's site layout, not a property of any one
// site: the directory site roots are created under and the directory the
// rendered site files live in. They are metadata the panel needs before it has
// read a site — a create form has to name the prefix it is about to use, and a
// path label has to show where a file will land. They are the same values the
// agent writes with (SiteOptions.WebRoot/ConfDir), so a panel that echoes them
// cannot disagree with the agent about where a site lives.
type SiteList struct {
	Items   []Site `json:"items"`
	HasMore bool   `json:"has_more"`
	WebRoot string `json:"web_root"`
	ConfDir string `json:"conf_dir"`
	// Nginx is the resolved web-server availability (store nginx/OpenResty or
	// PATH), additive so older panels ignore it and newer ones stop inventing
	// a ready state.
	Nginx *SiteNginxState `json:"nginx,omitempty"`
}

// SiteNginxState is the site page's readiness probe: the binary resolution
// result only, never an `nginx -T` run.
type SiteNginxState struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
	Msg  string `json:"msg,omitempty"`
	Bin  string `json:"bin,omitempty"`
}
