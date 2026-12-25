package jobs

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func TestShellKeysFollowTheFeature(t *testing.T) {
	r, agent := newRun(t)
	shop, blog := newSite(t, r, "shop"), newSite(t, r, "blog")
	var pairs []string
	for i, k := range []db.AddSshKeyParams{{SiteID: shop.ID, Shell: 1}, {SiteID: shop.ID}, {SiteID: blog.ID, Shell: 1}} {
		public, _, _ := ed25519.GenerateKey(rand.Reader)
		key, err := ssh.NewPublicKey(public)
		if err != nil {
			t.Fatal(err)
		}
		k.Name, k.PublicKey = "k", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		pairs = append(pairs, k.PublicKey, fmt.Sprint("key", i))
		if _, err := r.Store.AddSshKey(t.Context(), k); err != nil {
			t.Fatal(err)
		}
	}
	names := strings.NewReplacer(pairs...)
	job := func(kind string, args any) {
		t.Helper()
		raw, _ := json.Marshal(args)
		if err := handlers[kind](t.Context(), r, raw); err != nil {
			t.Fatal(err)
		}
	}
	lists := func(want string) {
		t.Helper()
		if got := names.Replace(fmt.Sprint(agent.inputs("site.shell_keys", "keys"))); got != want {
			t.Fatalf("lists: %s, want %s", got, want)
		}
	}
	job("site.ssh_keys", SiteArgs{SiteID: shop.ID})
	lists("[]")
	on, off := FeatureArgs{Name: "ssh", Enabled: true}, FeatureArgs{Name: "ssh"}
	agent.on("site.shell_keys", func(map[string]any) (any, error) { return nil, errors.New("the account is missing") })
	if err := switchFeature(t.Context(), r, on); err == nil || features.Enabled(t.Context(), r.Store, "ssh") {
		t.Fatalf("on without its account: %v", err)
	}
	agent.on("site.shell_keys", func(map[string]any) (any, error) { return struct{}{}, nil })
	agent.forget()
	job("feature.set", on)
	job("site.ssh_keys", SiteArgs{SiteID: shop.ID})
	if err := r.Store.SetSiteTrash(t.Context(), db.SetSiteTrashParams{State: "trashed", TrashID: "20260101-abcdefgh", TrashedAt: 1, ID: blog.ID}); err != nil {
		t.Fatal(err)
	}
	job("site.purge", SiteArgs{SiteID: blog.ID})
	job("feature.set", off)
	lists("[[key0 key2] [key0 key2] [key0] []]")
}
