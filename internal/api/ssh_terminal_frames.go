package api

// The external SSH terminal reuses the node terminal's browser frame contract:
// text JSON control frames, base64 output, one opened/exit/error sequence. That
// is what lets one session hook render both targets.

type sshTicketRequest struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

type sshTicketBody struct {
	Ticket    string `json:"ticket"`
	ExpiresIn int    `json:"expires_in"`
	WSPath    string `json:"ws_path"`
}

type sshServerFrame struct {
	Type     string `json:"type"`
	Data     []byte `json:"data,omitempty"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message,omitempty"`
	Reason   string `json:"reason,omitempty"`
	User     string `json:"user,omitempty"`
	Shell    string `json:"shell,omitempty"`
	Target   string `json:"target,omitempty"`
	Root     bool   `json:"root,omitempty"`
	Cols     uint16 `json:"cols,omitempty"`
	Rows     uint16 `json:"rows,omitempty"`
	ExitCode int    `json:"exit_code,omitempty"`
}

type sshClientFrame struct {
	Type   string `json:"type"`
	Data   string `json:"data,omitempty"`
	Cols   uint16 `json:"cols,omitempty"`
	Rows   uint16 `json:"rows,omitempty"`
	Reason string `json:"reason,omitempty"`
}
