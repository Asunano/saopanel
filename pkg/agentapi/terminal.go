package agentapi

// DomainTerminal is the interactive terminal domain in Capabilities.Domains
// (agent-api §9.14). It lands with the P4a-10 ticket + WebSocket endpoint, so
// the name lives here with the other later domains instead of the P1 list in
// types.go.
//
// Unlike every other domain the terminal read flag is false: there is no way
// to read a session, only to open one (write=true, approval-gated) and to
// stream its bytes (streaming=["terminal"]). The payloads below are the HTTP
// ticket and the JSON control frames the WebSocket bridge speaks; the PTY
// bytes themselves stay inside protocol.TerminalInput/TerminalOutput.
const DomainTerminal = "terminal"

// WebSocket control frame types. Binary frames are PTY bytes and carry no type;
// every text frame is one of these.
const (
	TerminalMessageOpened = "opened"
	TerminalMessageOutput = "output"
	TerminalMessageExit   = "exit"
	TerminalMessageError  = "error"
	TerminalMessageInput  = "input"
	TerminalMessageResize = "resize"
	TerminalMessageClose  = "close"
)

// TerminalTicketRequest is the optional POST /v1/terminal/tickets body. Target
// is a container name or id (empty means the host shell); Shell is a name from
// the agent's closed set (empty means the agent default). Cwd is the host
// shell's initial directory; the agent validates it when the PTY starts.
// Cols and Rows are the initial PTY size; zero keeps 80x24.
type TerminalTicketRequest struct {
	Target string `json:"target,omitempty"`
	Shell  string `json:"shell,omitempty"`
	Cwd    string `json:"cwd,omitempty"`
	Cols   uint16 `json:"cols,omitempty"`
	Rows   uint16 `json:"rows,omitempty"`
}

// TerminalTicket is the 201 answer of POST /v1/terminal/tickets. The ticket is
// a 32-byte base64url secret, expires in 60 seconds and can upgrade once.
// WSPath is the endpoint the ticket goes to; the client appends ?ticket=.
type TerminalTicket struct {
	Ticket    string `json:"ticket"`
	ExpiresIn int    `json:"expires_in"`
	WSPath    string `json:"ws_path"`
}

// TerminalWSOpened is the server's acknowledgement that the PTY exists. Root
// is false when the agent itself is not root; target echoes a container attach,
// and cwd is the resolved host shell directory (empty inside a container).
type TerminalWSOpened struct {
	Type   string `json:"type"`
	User   string `json:"user"`
	Root   bool   `json:"root"`
	Shell  string `json:"shell"`
	Cols   uint16 `json:"cols"`
	Rows   uint16 `json:"rows"`
	Target string `json:"target"`
	Cwd    string `json:"cwd,omitempty"`
}

// TerminalWSOutput carries raw PTY bytes. []byte is base64 in JSON, which
// survives arbitrary UTF-8, control bytes and partial runes.
type TerminalWSOutput struct {
	Type string `json:"type"`
	Data []byte `json:"data"`
}

// TerminalWSExit is the final frame: the shell or container ended.
type TerminalWSExit struct {
	Type   string `json:"type"`
	Code   int    `json:"code"`
	Reason string `json:"reason"`
}

// TerminalWSError reports an open or protocol failure. It is distinct from
// exit because Code is a string here and an int in the exit frame.
type TerminalWSError struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// TerminalWSClient is one client → agent control frame. Data is the base64 PTY
// input for "input"; the other types leave it zero.
type TerminalWSClient struct {
	Type   string `json:"type"`
	Data   []byte `json:"data,omitempty"`
	Cols   uint16 `json:"cols,omitempty"`
	Rows   uint16 `json:"rows,omitempty"`
	Reason string `json:"reason,omitempty"`
}
