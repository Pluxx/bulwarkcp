package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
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

func HashPassword(password string) (string, error) {
	if utf8.RuneCountInString(password) < 12 {
		return "", Message("use at least 12 characters")
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(derive(password, salt, argonTime, argonMemory, argonThreads))), nil
}

func derive(password string, salt []byte, time, memory uint32, threads uint8) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(password), salt, time, memory, threads, 32)
}

func CheckPassword(hash, password string) bool {
	var v int
	var memory, time uint32
	var threads uint8
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	if _, err := fmt.Sscanf(parts[2]+" "+parts[3], "v=%d m=%d,t=%d,p=%d", &v, &memory, &time, &threads); err != nil || v != argon2.Version {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	return subtle.ConstantTimeCompare(derive(password, salt, time, memory, threads), want) == 1
}

// dummyHash makes a sign-in with an unknown address as slow as one with a wrong password.
// A constant, because making one at startup would leave 19 MB behind in every process that imports this package.
const dummyHash = "$argon2id$v=19$m=19456,t=2,p=1$bm90IGEgcmVhbCBzYWx0IQ$bm90IGEgcmVhbCBoYXNoLCBuZXZlciBtYXRjaGVzISE"
