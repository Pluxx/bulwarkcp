package api

import (
	"slices"
	"testing"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func TestSiteWithoutCertificate(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.site("mine"), a.site("other")
	dev := a.as(auth.RoleDeveloper, mine.ID)
	path := "/sites/" + itoa(int(mine.ID)) + "/certificate"
	kinds := func() (out []string) {
		rows, err := a.Store.ListJobs(t.Context(), db.ListJobsParams{})
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range rows {
			out = append(out, j.Kind)
		}
		return out
	}
	give := func(state string, renewAt, notAfter int64) int64 {
		t.Helper()
		a.exec(`DELETE FROM jobs`)
		a.exec(`UPDATE sites SET certificate_id = NULL`)
		a.exec(`DELETE FROM certificates`)
		c, err := a.Store.CreateCertificate(t.Context(), db.CreateCertificateParams{Name: "mine.test", Domains: `["mine.test"]`, Kind: "acme", Challenge: "http-01", RenewAt: renewAt, CreatedAt: 1})
		if err != nil {
			t.Fatal(err)
		}
		a.exec(`UPDATE certificates SET state = ?, not_after = ? WHERE id = ?`, state, notAfter, c.ID)
		a.exec(`UPDATE sites SET certificate_id = ? WHERE id = ?`, c.ID, mine.ID)
		return c.ID
	}
	later := time.Now().Add(time.Hour).Unix()

	dev.want(409, "no_certificate", "DELETE", path, nil)
	dev.want(404, "not_found", "DELETE", "/sites/"+itoa(int(other.ID))+"/certificate", nil)
	give("pending", later, 0)
	dev.want(409, "running", "DELETE", path, nil)

	give("failed", later, 0)
	dev.want(202, "", "DELETE", path, nil)
	if got := kinds(); len(got) != 2 || !slices.Contains(got, "site.apply") || !slices.Contains(got, "certificate.delete") {
		t.Fatalf("a request that never worked: %v", got)
	}
	give("valid", later, later)
	dev.want(202, "", "DELETE", path, nil)
	if site, err := a.Store.GetSite(t.Context(), mine.ID); err != nil || site.CertificateID != nil || !slices.Equal(kinds(), []string{"site.apply"}) {
		t.Fatalf("a working one stays for later: %v %v %v", site.CertificateID, kinds(), err)
	}
	give("failed", later, 0)
	a.exec(`UPDATE sites SET certificate_id = (SELECT id FROM certificates) WHERE id = ?`, other.ID)
	dev.want(202, "", "DELETE", path, nil)
	if !slices.Equal(kinds(), []string{"site.apply"}) {
		t.Fatalf("another site uses it: %v", kinds())
	}
	a.as(auth.RoleAdmin).want(422, "invalid", "POST", "/certificates", map[string]any{"domains": []string{"nas.local"}, "challenge": "http-01"})
}
