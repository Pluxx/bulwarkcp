package redact

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// The one list of names that hold secrets. Names are compared in snake_case, see plainName.
var (
	// anywhere in a name, such as DB_PASSWORD_FILE or client-secret-v2
	secretParts = regexp.MustCompile(`passw|pass_?phrase|pass_?code|pwd|pswd|(?:totp|otp|mfa|2fa)_?seed|(?:db|user|mail|smtp|ftp|sql|root|admin|redis)_?pass|` +
		`kennwort|mot_?de_?passe|contrase(?:ñ|n)a|contrasenha|senha|wachtwoord|secret|token|credential|cookie|authorization|csrf|xsrf|signature|sess(?:ion)?_?id|` +
		`(?:api|access|private|encryption|app|auth|signing|master|license|account|shared|storage|service|deploy|webhook|hmac|jwt|aes|crypt)_?key|requirepass|masterauth`)
	// only at the end of a name, such as DB_PASS or smtp.auth
	secretEnds = []string{"pass", "pw", "auth", "salt", "sid", "otp", "pin", "dsn"}
	// only as the whole name
	secretWholes = []string{"key", "sig"}
	// only as a parameter in a web address, where these are one-time codes more often than not
	secretParameters = []string{"code", "hash", "ticket"}
	// nginx directives that end in _pass name a server
	notSecret = regexp.MustCompile(`^(?:proxy|fastcgi|uwsgi|scgi|grpc|memcached)_pass$|^no_|public_key`)
	camel     = regexp.MustCompile(`([a-z0-9])([A-Z])`)
)

func plainName(name string) string {
	name = strings.ToLower(camel.ReplaceAllString(name, "${1}_${2}"))
	return strings.Trim(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return '_'
	}, name), "_")
}

// SecretKey reports whether a field of this name holds a secret.
func SecretKey(name string) bool {
	name = plainName(name)
	if notSecret.MatchString(name) {
		return false
	}
	return secretParts.MatchString(name) || slices.Contains(secretEnds, name[strings.LastIndexByte(name, '_')+1:]) || slices.Contains(secretWholes, name)
}

func secretParameter(name string) bool {
	return SecretKey(name) || slices.Contains(secretParameters, plainName(name))
}
