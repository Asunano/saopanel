package protocol

// Terminal frames are a separate stream on the existing panel → agent link.
// The panel never sends a command string: it opens one fixed interactive shell
// and then only writes bytes to the PTY. Unknown frame types stay ignorable,
// so this addition does not change the protocol version.
const (
	TypeTerminalOpen   = "terminal.open"   // panel → agent
	TypeTerminalOpened = "terminal.opened" // agent → panel, shell is ready
	TypeTerminalInput  = "terminal.input"  // panel → agent, raw PTY bytes
	TypeTerminalOutput = "terminal.output" // agent → panel, raw PTY bytes
	TypeTerminalResize = "terminal.resize" // panel → agent
	TypeTerminalClose  = "terminal.close"  // panel → agent
	TypeTerminalExit   = "terminal.exit"   // agent → panel
	TypeTerminalError  = "terminal.error"  // agent → panel
)

// TerminalOpen asks the agent to allocate one PTY. There is deliberately no
// shell or command field: the agent owns both, so a compromised panel cannot
// turn this frame into arbitrary argument injection.
type TerminalOpen struct {
	ID   string `json:"id"`
	Cols uint16 `json:"cols,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
	// Target is a container name or id. Empty means the host shell, which is
	// what this frame has always meant; a value asks the agent to attach to that
	// container through the Engine API instead of starting a local shell.
	Target string `json:"target,omitempty"`
	// Shell is a choice from a closed set the agent validates (sh, bash, ash).
	// It is a name, never a path and never an argv.
	Shell string `json:"shell,omitempty"`
	// Cwd is the host shell's initial working directory. The agent validates
	// it as an absolute, existing directory before starting the PTY; empty
	// means the agent's safe workdir. Container sessions ignore it.
	Cwd string `json:"cwd,omitempty"`
}

// TerminalOpened is the acknowledgement that the PTY exists. Root is false
// when the agent itself is not root; the UI must show that instead of
// pretending the session is privileged.
type TerminalOpened struct {
	ID    string `json:"id"`
	User  string `json:"user"`
	Root  bool   `json:"root"`
	Shell string `json:"shell"`
	Cols  uint16 `json:"cols"`
	Rows  uint16 `json:"rows"`
	// Target echoes the container this session is attached to, so the page can
	// label the tab without trusting its own memory.
	Target string `json:"target,omitempty"`
	// Cwd is the resolved host shell directory. Empty for a container session,
	// whose working directory belongs to the image.
	Cwd string `json:"cwd,omitempty"`
}

// TerminalInput and TerminalOutput carry raw bytes. JSON encodes []byte as
// base64, which survives arbitrary UTF-8, control bytes and partial runes.
type TerminalInput struct {
	ID   string `json:"id"`
	Data []byte `json:"data"`
}

type TerminalOutput struct {
	ID   string `json:"id"`
	Data []byte `json:"data"`
}

type TerminalResize struct {
	ID   string `json:"id"`
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

type TerminalClose struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

type TerminalExit struct {
	ID     string `json:"id"`
	Code   int    `json:"code"`
	Reason string `json:"reason,omitempty"`
}

type TerminalError struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Msg  string `json:"msg,omitempty"`
}

// TerminalEvent is the panel-side fan-out shape consumed by the terminal
// module. Type is one of output, exit or error.
type TerminalEvent struct {
	Type     string `json:"type"`
	Data     []byte `json:"data,omitempty"`
	Code     string `json:"code,omitempty"`
	Msg      string `json:"msg,omitempty"`
	Reason   string `json:"reason,omitempty"`
	ExitCode int    `json:"exit_code,omitempty"`
}
