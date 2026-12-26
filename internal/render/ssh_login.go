package render

import "fmt"

const (
	SSHLoginPath  = "/etc/ssh/sshd_config.d/00-bulwarkcp.conf"
	SSHRevertUnit = "bulwarkcp-ssh-revert.service"
	SSHSocket     = "ssh.socket"
	SSHService    = "ssh.service"
)

var rootLogins = map[string]string{"no": "no", "keys": "prohibit-password", "yes": "yes"}

// SSHLogin decides how people sign in. port 0 leaves the port to the other files: sshd would listen on theirs as well.
func SSHLogin(port int, root string, password bool) (File, error) {
	value, ok := rootLogins[root]
	if !ok || port < 0 || port > 65535 {
		return File{}, fmt.Errorf("no such SSH setting: port %d, root %q", port, root)
	}
	content, err := execute("sshd-login.tmpl", map[string]any{"Port": port, "Root": value, "Password": password})
	return File{Path: SSHLoginPath, Content: content, Mode: 0o644}, err
}

// SSHRevert takes an unconfirmed change back when the server starts, because the timer for that is gone by then.
func SSHRevert() ([]File, error) {
	return renderAll([]item{{true, "ssh-revert-service.tmpl", File{Path: UnitDir + SSHRevertUnit}}}, nil)
}
