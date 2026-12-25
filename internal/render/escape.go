package render

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The helpers quote values for one config syntax each. They fail instead of guessing when a value can't be expressed.

func printable(s string) error {
	if !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return fmt.Errorf("%q contains control characters", clip(s))
	}
	return nil
}

func clip(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

// nginxLiteral quotes a value nginx takes as it is, such as a location name.
func nginxLiteral(s string) (string, error) {
	if err := printable(s); err != nil {
		return "", err
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`, nil
}

// nginxValue quotes a value in which nginx would expand variables. nginx has no escape for "$".
func nginxValue(s string) (string, error) {
	if strings.Contains(s, "$") {
		return "", fmt.Errorf("%q contains a dollar sign", clip(s))
	}
	return nginxLiteral(s)
}

// nginxRoot quotes a document root, which leads into nothing for a path with "..", see paths.tmpl.
func nginxRoot(s string) (string, error) {
	quoted, err := nginxValue(s)
	return `"$bcp_outside` + strings.TrimPrefix(quoted, `"`), err
}

// unitArg quotes one word of a systemd unit. "%" starts a specifier everywhere; "$" is only special in Exec lines,
// where the templates switch the expansion off with the ":" prefix.
func unitArg(s string) (string, error) {
	if err := printable(s); err != nil {
		return "", err
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(s) + `"`, nil
}

// unitRaw is for settings that take the rest of the line, such as WorkingDirectory=.
func unitRaw(s string) (string, error) {
	if err := printable(s); err != nil {
		return "", err
	}
	if s == "" || strings.TrimSpace(s) != s || strings.HasSuffix(s, `\`) {
		return "", fmt.Errorf("%q starts or ends with an unsupported character", clip(s))
	}
	return strings.ReplaceAll(s, "%", "%%"), nil
}

// envFileValue quotes a value for systemd's EnvironmentFile=, which expands nothing.
func envFileValue(s string) (string, error) {
	if err := printable(s); err != nil {
		return "", err
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`").Replace(s) + `"`, nil
}

// iniValue quotes a value for a PHP-FPM config, whose parser expands ${…} and has unreliable escapes.
func iniValue(s string) (string, error) {
	if err := printable(s); err != nil {
		return "", err
	}
	if strings.ContainsAny(s, "\"\\$") {
		return "", fmt.Errorf("%q contains characters PHP-FPM cannot take", clip(s))
	}
	return `"` + s + `"`, nil
}

// caddyValue quotes one word of a Caddyfile, where braces mark placeholders that can read the environment.
func caddyValue(s string) (string, error) {
	if err := printable(s); err != nil {
		return "", err
	}
	if strings.ContainsAny(s, "\"\\`{}$") {
		return "", fmt.Errorf("%q contains characters a Caddyfile cannot take", clip(s))
	}
	return `"` + s + `"`, nil
}
