package api

import (
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
)

func TestFetchFile(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.site("mine"), a.site("other")
	dev := a.as(auth.RoleDeveloper, mine.ID)
	input := func(url, folder, name string) map[string]any {
		return map[string]any{"url": url, "folder": folder, "name": name, "overwrite": true}
	}
	path := sitePathOf(mine, "/files/fetch")
	dev.want(404, "not_found", "POST", sitePathOf(other, "/files/fetch"), input("https://example.com/a.zip", ".", ""))
	a.as(auth.RoleViewer, mine.ID).want(403, "forbidden", "POST", path, input("https://example.com/a.zip", ".", ""))
	for _, bad := range []map[string]any{
		input("ftp://example.com/a.zip", ".", ""), input("https://me:s3cret@example.com/a.zip", ".", ""), input("http://127.0.0.1/a", ".", ""), input("http://169.254.169.254/latest", ".", ""),
		input("https://example.com/a.zip", "../x", ""), input("https://example.com/a.zip", "/etc", ""), input("https://example.com/a.zip", ".", "../a"), input("https://example.com/a.zip", "x", ".."),
		input("https://example.com/a.zip", ".", "a\nb"), input("https://example.com/%zz", ".", ""),
	} {
		dev.want(422, "invalid", "POST", path, bad)
	}
	id := int64(dev.want(202, "", "POST", path, input("https://example.com/a.zip?token=s3cret", "up", ""))["job_id"].(float64))
	job, err := a.Store.GetJob(t.Context(), id)
	if err != nil || job.Title != "Load a file from example.com into mine" || job.LockKey != jobs.FetchLock(dev.user.ID) {
		t.Errorf("%+v %v", job, err)
	}
	for _, table := range []string{"SELECT count(*) FROM audit WHERE detail LIKE '%s3cret%'", "SELECT count(*) FROM jobs WHERE args_enc LIKE '%s3cret%'", "SELECT count(*) FROM events WHERE data LIKE '%s3cret%'"} {
		if a.number(table) != 0 {
			t.Errorf("the token leaked: %s", table)
		}
	}
	if a.number("SELECT count(*) FROM audit WHERE detail LIKE '%example.com%'") != 1 {
		t.Error("the audit log doesn't name the host")
	}
}
