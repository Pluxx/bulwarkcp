package apps

import (
	"testing"

	"bulwarkcp/internal/agent/validate"
)

func TestConstraint(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"typo3", "8.1"}: "", {"typo3", "8.2"}: "^14", {"typo3", "8.5"}: "^14", {"typo3", "8.6"}: "",
		{"drupal", "8.2"}: "", {"drupal", "8.3"}: "^11", {"drupal", "8.5"}: "^12",
		{"symfony", "8.1"}: "", {"symfony", "8.2"}: "^7.4", {"symfony", "8.4"}: "^8", {"symfony", "8.10"}: "^8",
		{"astro", "8.4"}: "", {"typo3", ""}: "", {"typo3", "../x"}: "",
	} {
		if got, err := Constraint(in[0], in[1]); got != want || (err == nil) != (want != "") {
			t.Errorf("%v: %q %v", in, got, err)
		}
	}
}

func TestCheckAdmin(t *testing.T) {
	for in, want := range map[[3]string]string{
		{"typo3", "dana", "Correct-horse-1"}: "", {"typo3", "Dana", "Correct-horse-1"}: "admin_user",
		{"typo3", "dana", "correct-horse-1"}: "admin_password", {"typo3", "dana", "Correcthorse12"}: "admin_password",
		{"drupal", "Dana", "correct horse"}: "",
	} {
		if got, _ := CheckAdmin(in[0], in[1], in[2]); got != want {
			t.Errorf("%v: %q", in, got)
		}
	}
}

func TestSnippets(t *testing.T) {
	for _, a := range All {
		if err := validate.NginxSnippet(a.Snippet); err != nil {
			t.Errorf("%s: %v", a.ID, err)
		}
	}
}
