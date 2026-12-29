package api

import (
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
)

func TestManyFilesAreCheckedBeforeTheAgent(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	site, other := a.site("shop"), a.site("blog")
	p := a.as(auth.RoleDeveloper, site.ID)
	remove := func(names []string, folder string) (string, map[string]any) {
		return sitePathOf(site, "/files/remove"), map[string]any{"folder": folder, "names": names}
	}
	many := make([]string, maxNames+1)
	for i := range many {
		many[i] = "f" + itoa(i)
	}
	for _, names := range [][]string{many, {"a/b"}, {".."}, {"a", "a"}, {""}} {
		path, body := remove(names, ".")
		if w := p.do("POST", path, body); w.Code < 400 {
			t.Errorf("%.20v: %d", names, w.Code)
		}
	}
	path, body := remove([]string{"a"}, "../x")
	p.want(422, "invalid", "POST", path, body)
	p.want(422, "invalid", "POST", sitePathOf(site, "/files/trash/restore"), map[string]any{"ids": []string{"../../etc"}})
	p.want(404, "", "POST", sitePathOf(other, "/files/remove"), map[string]any{"folder": ".", "names": []string{"a"}})
	a.as(auth.RoleViewer, site.ID).want(403, "", "POST", sitePathOf(site, "/files/move"), map[string]any{"folder": ".", "names": []string{"a"}, "to": "b"})
}

func TestBackupMarksAreChecked(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	site := a.site("shop")
	p := a.as(auth.RoleDeveloper, site.ID)
	id := strings.Repeat("a", 64)
	p.want(422, "invalid", "POST", sitePathOf(site, "/backups/note"), map[string]any{"id": id, "note": "two\nlines"})
	p.want(422, "invalid", "POST", sitePathOf(site, "/backups/note"), map[string]any{"id": "../x", "note": "x"})
	p.want(404, "", "POST", sitePathOf(site, "/backups/note"), map[string]any{"id": id, "note": "no plan yet"})
	p.want(422, "invalid", "GET", sitePathOf(site, "/backups/files?snapshot="+id+"&path=..%2Fx"), nil)
	p.want(422, "invalid", "POST", sitePathOf(site, "/backups/restore"), map[string]any{"snapshot": id, "in_place": true, "path": "a"})
}
