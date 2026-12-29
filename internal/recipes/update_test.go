package recipes

import (
	"strings"
	"testing"
)

func TestStepBetweenImages(t *testing.T) {
	for _, c := range []struct {
		from, to string
		want     step
	}{
		{"nextcloud:35.0.4-apache", "nextcloud:35.0.5-apache", small},
		{"nextcloud:35.0.4-apache", "nextcloud:36.0.0-apache", big},
		{"nextcloud:35.0.5-apache", "nextcloud:35.0.4-apache", back},
		{"n8nio/n8n:3.9.0", "n8nio/n8n:3.10.0", small},
		{"ghcr.io/plausible/community-edition:v3.2.2", "ghcr.io/plausible/community-edition:v3.2.3", small},
		{"factoriotools/factorio:stable-2.1.28", "factoriotools/factorio:stable-2.1.30", small},
		{"itzg/minecraft-server:2026.12.1-java25", "itzg/minecraft-server:2026.12.2-java26", big},
		{"postgres:16.16-alpine", "postgres:16.17-alpine", small},
		{"postgres:16.16-alpine", "postgres:17.1-alpine", big},
		{"mariadb:11.8.10", "mariadb:11.8.11", small},
		{"mariadb:11.8.10", "mariadb:12.0.1", big},
		{"mariadb:11.8.10", "mariadb:11.9.1", big},
		{"a/b:0.4.1", "a/b:0.5.0", big},
		{"a/b:0.4.1", "a/b:0.4.2", small},
		{"a/b:1.4@sha256:1", "a/b:1.4@sha256:2", small},
		{"a/b:1.4", "c/b:1.5", big},
		{"a/b:edge", "a/b:nightly", big},
	} {
		if got := parseImage(c.from).stepTo(parseImage(c.to)); got != c.want {
			t.Errorf("%s to %s: %d, want %d", c.from, c.to, got, c.want)
		}
	}
}

func TestUpdateOfAnApp(t *testing.T) {
	r := recipe(t, "nextcloud")
	project, err := r.Render(r.Example())
	if err != nil {
		t.Fatal(err)
	}
	tag := parseImage(r.Image).tag
	major, _, _ := strings.Cut(tag, ".")
	with := func(old, text string) string { return strings.ReplaceAll(project.Compose, old, text) }
	update := func(compose string) *Update {
		t.Helper()
		u, err := r.Update(compose)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	if u := update(project.Compose); u != nil {
		t.Errorf("the same version: %+v", u)
	}
	if u := update(with("nextcloud:"+major+".", "nextcloud:99.")); u != nil {
		t.Errorf("offers an older version: %+v", u)
	}
	if u := update(with("nextcloud:"+major+".", "nextcloud:1.")); u == nil || u.Small || u.Image != "nextcloud" || !strings.HasPrefix(u.From, "1.") || u.To != tag {
		t.Errorf("a big step: %+v", u)
	}
	if u := update(with("nextcloud:"+tag, "nextcloud:"+major+".0.0-apache")); u == nil || !u.Small {
		t.Errorf("a small step: %+v", u)
	}
	if u := update(with("mariadb:", "mariadb:1.")); u == nil || u.Small || u.Image != "mariadb" {
		t.Errorf("another database: %+v", u)
	}
	if u := update(with("nextcloud:"+tag, "nextcloud:"+major+".0.0-apache") + "\n"); u == nil || !strings.Contains(u.Images, r.Image) {
		t.Errorf("does not name the new version: %+v", u)
	}
}

func TestOptionalPasswordsAreNotMadeUp(t *testing.T) {
	r := recipe(t, "factorio")
	in := r.Example()
	project, err := r.Render(in)
	if err != nil || project.Values["token"] != "" || project.Values["game_password"] == "" {
		t.Errorf("%q, %v", project.Values["token"], err)
	}
	in.Values["token"] = "short"
	if _, err := r.Render(in); err == nil {
		t.Error("took a token that is too short")
	}
}

func TestSavegamePathTakesTheFields(t *testing.T) {
	r := recipe(t, "terraria")
	if got := r.Savegame.PathFor(map[string]string{"world": "Mine"}); got != "Mine.wld" {
		t.Error(got)
	}
}
