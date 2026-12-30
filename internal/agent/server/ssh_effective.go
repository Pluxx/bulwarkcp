package server

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/render"
)

// sshdValues is what "sshd -T" says: every setting in lower case, with all of its values.
type sshdValues map[string][]string

// sshdConfig asks sshd what is in force for a user who comes from the internet, or in general without a name.
func sshdConfig(ctx context.Context, username string) (sshdValues, error) {
	// sshd refuses to answer without this folder, which exists only once it has run: not yet at boot, or with ssh.socket.
	if err := ensureFolder("/run/sshd", 0o755, 0, 0); err != nil {
		return nil, err
	}
	args := []string{"-T"}
	if username != "" { // all parts are needed: a Match block that asks for a missing one is an error
		general, err := sshdConfig(ctx, "")
		if err != nil {
			return nil, err
		}
		port := "22"
		if ports := general.ports(); len(ports) > 0 { // a block can also ask for the port
			port = strconv.Itoa(int(ports[0]))
		}
		args = append(args, "-C", "user="+username+",host=client.invalid,addr=203.0.113.1,laddr=198.51.100.1,lport="+port+",rdomain=")
	}
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Sshd, Args: args})
	if err != nil {
		return nil, sshdError(err)
	}
	return parseSSHD(text), nil
}

func parseSSHD(text string) sshdValues {
	v := sshdValues{}
	for line := range strings.Lines(text) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		v[key] = append(v[key], strings.TrimSpace(value))
	}
	return v
}

func (v sshdValues) is(key, value string) bool { return slices.Contains(v[key], value) }

func (v sshdValues) words(key string) []string { return strings.Fields(strings.Join(v[key], " ")) }

func (v sshdValues) ports() []uint16 {
	var text strings.Builder
	for _, key := range []string{"port", "listenaddress"} {
		for _, value := range v[key] {
			text.WriteString(key + " " + value + "\n")
		}
	}
	return parseSSHPorts(text.String(), "")
}

// rootLogin is the panel's word for PermitRootLogin.
func (v sshdValues) rootLogin() string {
	switch {
	case v.is("permitrootlogin", "yes"):
		return "yes"
	case v.is("permitrootlogin", "no"):
		return "no"
	}
	return "keys"
}

// password reports whether a password alone is enough, also when PAM asks for it.
func (v sshdValues) password() bool {
	plain := v.is("passwordauthentication", "yes")
	asked := v.is("kbdinteractiveauthentication", "yes") && v.is("usepam", "yes")
	return v.enough(func(method string) bool {
		return method == "password" && plain || method == "keyboard-interactive" && asked
	})
}

func (v sshdValues) key() bool {
	return v.is("pubkeyauthentication", "yes") && v.enough(func(method string) bool { return method == "publickey" })
}

// enough looks for a way in that needs only methods which have works. AuthenticationMethods can ask for several.
func (v sshdValues) enough(works func(method string) bool) bool {
	ways := v.words("authenticationmethods")
	if len(ways) == 0 || slices.Contains(ways, "any") {
		ways = []string{"publickey", "password", "keyboard-interactive"}
	}
	return slices.ContainsFunc(ways, func(way string) bool {
		return !slices.ContainsFunc(strings.Split(way, ","), func(method string) bool {
			name, _, _ := strings.Cut(method, ":")
			return !works(name)
		})
	})
}

// admits follows AllowUsers and its siblings. A pattern with an address counts for the user: the panel can't know where people sit.
func (v sshdValues) admits(name string, groups []string) bool {
	matches := func(key, name string) bool {
		return slices.ContainsFunc(v.words(key), func(p string) bool { return matchSSHName(p, name) })
	}
	inGroup := func(key string) bool {
		return slices.ContainsFunc(groups, func(g string) bool { return matches(key, g) })
	}
	switch {
	case matches("denyusers", name), inGroup("denygroups"):
		return false
	case len(v.words("allowusers")) > 0 && !matches("allowusers", name):
		return false
	}
	return len(v.words("allowgroups")) == 0 || inGroup("allowgroups")
}

var noClasses = strings.NewReplacer(`\`, `\\`, `[`, `\[`)

func matchSSHName(pattern, name string) bool {
	pattern, _, _ = strings.Cut(pattern, "@")
	ok, err := path.Match(noClasses.Replace(pattern), name)
	return ok && err == nil
}

const sshdMain = "/etc/ssh/sshd_config"

// conditional collects what Match blocks outside the panel's own files say about the sign-in. Whom they hit can depend on an address,
// so "sshd -T" doesn't show all of it.
type conditional struct {
	found bool
	password,
	root bool // some block allows it
}

func conditionalSSH() (c conditional) {
	c.read(sshdMain, false, 0)
	return c
}

func (c *conditional) read(file string, inMatch bool, depth int) {
	text, err := os.ReadFile(file)
	if err != nil || depth > 16 { // as deep as sshd goes
		return
	}
	for line := range strings.Lines(string(text)) {
		key, value := sshdLine(line)
		switch key {
		case "match":
			inMatch = !strings.EqualFold(value, "all")
		case "include":
			for pattern := range strings.FieldsSeq(value) {
				c.include(strings.Trim(pattern, `"`), inMatch, depth)
			}
		default:
			if inMatch {
				c.note(key, value)
			}
		}
	}
}

func (c *conditional) include(pattern string, inMatch bool, depth int) {
	if !path.IsAbs(pattern) {
		pattern = "/etc/ssh/" + pattern
	}
	files, _ := filepath.Glob(pattern) // fails only on a bad pattern, which sshd refuses, too
	for _, file := range files {
		if file != render.SSHLoginPath && file != render.SFTPPath {
			c.read(file, inMatch, depth+1)
		}
	}
}

func (c *conditional) note(key, value string) {
	yes := strings.EqualFold(value, "yes")
	switch key {
	case "passwordauthentication", "kbdinteractiveauthentication", "challengeresponseauthentication":
		c.found, c.password = true, c.password || yes
	case "permitrootlogin":
		c.found, c.root = true, c.root || yes
	case "authenticationmethods", "pubkeyauthentication", "allowusers", "denyusers", "allowgroups", "denygroups", "forcecommand",
		"authorizedkeysfile", "authorizedkeyscommand":
		c.found = true
	}
}

// sshdLine splits "Key value" or "Key=value".
func sshdLine(line string) (key, value string) {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "#") {
		return "", ""
	}
	at := strings.IndexAny(line, " \t=")
	if at < 0 {
		return strings.ToLower(line), ""
	}
	value = strings.TrimLeft(line[at:], " \t=")
	value, _, _ = strings.Cut(value, " #")
	return strings.ToLower(line[:at]), strings.Trim(strings.TrimSpace(value), `"`)
}

// keysForRoot is false for forced-commands-only, which opens no shell.
func (v sshdValues) keysForRoot() bool {
	return v.is("permitrootlogin", "yes") || v.is("permitrootlogin", "prohibit-password") || v.is("permitrootlogin", "without-password")
}
