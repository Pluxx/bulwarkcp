package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// OWASP's second recommended setting: strong enough, and light on a 1 GB server.
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
)

// hashing bounds memory use when many sign-ins arrive at once.
var hashing = make(chan struct{}, 4)

// giveBack returns the 19 MB of a hash to the system once no more follow. Go would keep them for hours.
var giveBack = sync.OnceValue(func() *time.Timer { return time.AfterFunc(giveBackAfter, debug.FreeOSMemory) })

const giveBackAfter = 5 * time.Second

func HashPassword(password string) (string, error) {
	if !allowedPassword(password) {
		return "", Message("use at least 12 characters, with an upper and a lower case letter, a digit and a special character such as $")
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(derive(password, salt, argonTime, argonMemory, argonThreads))), nil
}

// allowedPassword is the rule for new passwords. The forms check the same in password.ts.
func allowedPassword(password string) bool {
	special := func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }
	for _, kind := range []func(rune) bool{unicode.IsLower, unicode.IsUpper, unicode.IsDigit, special} {
		if !strings.ContainsFunc(password, kind) {
			return false
		}
	}
	return utf8.RuneCountInString(password) >= 12
}

func derive(password string, salt []byte, passes, memory uint32, threads uint8) []byte {
	hashing <- struct{}{}
	defer func() {
		giveBack().Reset(giveBackAfter)
		<-hashing
	}()
	return argon2.IDKey([]byte(password), salt, passes, memory, threads, 32)
}

func CheckPassword(hash, password string) bool {
	var v int
	var memory, passes uint32
	var threads uint8
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	if _, err := fmt.Sscanf(parts[2]+" "+parts[3], "v=%d m=%d,t=%d,p=%d", &v, &memory, &passes, &threads); err != nil || v != argon2.Version {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	return subtle.ConstantTimeCompare(derive(password, salt, passes, memory, threads), want) == 1
}

// dummyHash makes a sign-in with an unknown address as slow as one with a wrong password.
// A constant, because making one at startup would leave 19 MB behind in every process that imports this package.
const dummyHash = "$argon2id$v=19$m=19456,t=2,p=1$bm90IGEgcmVhbCBzYWx0IQ$bm90IGEgcmVhbCBoYXNoLCBuZXZlciBtYXRjaGVzISE"
