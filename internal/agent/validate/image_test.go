package validate

import (
	"strings"
	"testing"
)

func TestImageRef(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	for _, image := range []string{"nginx:1.29", "ghcr.io/me/app:1.4", "registry.example.com:5000/team/sub/app:v1", "me/app" + digest, "ghcr.io/me/app:1.4" + digest, "a--b__c.d/app:1"} {
		if err := ImageRef(image); err != nil {
			t.Errorf("%s: %v", image, err)
		}
	}
	for _, image := range []string{"", "nginx", "ghcr.io/me/app", "Me/app:1", "--help:1", "-v:1", "me/app:1 --privileged", "me/../app:1", "me//app:1", "http://ghcr.io/a:1", "me/app:1\n", "me/app@sha256:abc", "me/app:$(id)", "user@ghcr.io/a:1"} {
		if err := ImageRef(image); err == nil {
			t.Errorf("%q is accepted", image)
		}
	}
}

func TestGoPackage(t *testing.T) {
	for _, folder := range []string{".", "./cmd/server", "./cmd/a.b-c"} {
		if err := GoPackage(folder); err != nil {
			t.Errorf("%s: %v", folder, err)
		}
	}
	for _, folder := range []string{"", "..", "./..", "./../x", "cmd/server", "/etc", "./a b", "./...", "-x", "./-x", "./a;id"} {
		if err := GoPackage(folder); err == nil {
			t.Errorf("%q is accepted", folder)
		}
	}
}
