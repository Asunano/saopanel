package security

// Error is a coded failure the invoke dispatcher and HTTP mapper can recognise
// without importing a transport package.
type Error struct {
	CodeName string
	Msg      string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Code() string  { return e.CodeName }

func coded(code, msg string) error { return &Error{CodeName: code, Msg: msg} }

const (
	CodeAdminRequired     = "security_admin_required"
	CodeModuleOff         = "security_module_disabled"
	CodeAgentUnavailable  = "security_agent_unavailable"
	CodeConfirmInvalid    = "ssh_confirm_invalid"
	CodeRequestInvalid    = "security_request_invalid"
	CodeLoginsUnavailable = "security_logins_unavailable"
)
