package api

import (
	"testing"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func TestListAllCron(t *testing.T) {
	a, _ := newSystemAPI(t)
	one, two, gone := a.site("one"), a.site("two"), a.site("gone")
	for _, site := range []db.Site{one, two, gone} {
		if _, err := a.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{
			SiteID: site.ID, Name: "mail of " + site.Name, Schedule: "daily", Command: `["php","mail.php"]`, TimeoutS: 60, Enabled: 1, CreatedAt: time.Now().Unix(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	a.exec("UPDATE sites SET state = 'trashed' WHERE name = 'gone'")
	all := a.as(auth.RoleAdmin).list("/cron")
	if len(all) != 2 || all[0]["site"] != "one" || all[1]["job"].(map[string]any)["name"] != "mail of two" {
		t.Errorf("admin sees %v", all)
	}
	if own := a.as(auth.RoleViewer, two.ID).list("/cron"); len(own) != 1 || own[0]["site"] != "two" {
		t.Errorf("a viewer of one site sees %v", own)
	} else if command := own[0]["job"].(map[string]any)["command"].([]any); command[0] != "php" || command[1] != "…" {
		t.Errorf("a viewer reads the arguments: %v", command)
	}
	for _, role := range []auth.Role{auth.RoleDeveloper, auth.RoleCustomer} { // they save what they were shown
		if own := a.as(role, two.ID).list(sitePathOf(two, "/cron")); own[0]["command"].([]any)[1] != "mail.php" {
			t.Errorf("%s sees %v", role, own)
		}
	}
}
