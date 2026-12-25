package api

import (
	"fmt"
	"strings"
	"testing"

	"bulwarkcp/internal/assistant/packtest"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// No rule can tell that these words are passwords, only the panel knows.
func (a *testAPI) principal(userID int64) *auth.Principal {
	a.t.Helper()
	p, err := a.Auth.PrincipalFor(a.t.Context(), userID)
	if err != nil {
		a.t.Fatal(err)
	}
	return p
}

func TestKnownSecretsStayFromTheModel(t *testing.T) {
	answer := packtest.Reply{Blocks: []packtest.Block{packtest.Text(`{"cause":"a","risk":"b","next_step":"c"}`)}}
	a, claude, owner := assistantAPI(t, answer, answer, answer)
	mine, other := a.site("mine"), a.site("other")
	for site, value := range map[int64]string{mine.ID: "bananabread", other.ID: "gingersnaps"} {
		owner.want(202, "", "PUT", fmt.Sprintf("/sites/%d/env", site), map[string]string{"name": "API_KEY", "value": value})
	}
	// Git deploy without a webhook secret must not stop the assistant.
	if err := a.Store.SaveGitDeploy(t.Context(), db.SaveGitDeployParams{SiteID: mine.ID, Repository: "https://github.com/a/b", Ref: "main", Build: "[]", Shared: "[]", Keep: 3, WebhookEnc: []byte{}}); err != nil {
		t.Fatal(err)
	}
	job := a.jobWithLog(mine.ID, "sent bananabread and gingersnaps")

	text, failed := owner.robot("bot", `{sites: ["*"], allow: {observe: "*"}}`).use("get_job", map[string]any{"id": job})
	if failed || strings.Contains(text, "bananabread") || strings.Contains(text, "gingersnaps") {
		t.Errorf("tool result: %s", text)
	}

	explain := map[string]any{"kind": "log", "text": "bananabread gingersnaps"}
	owner.want(200, "", "POST", "/ai/explain", explain)
	if err := a.takeTurn(owner.user.ID); err != nil { // explanations share the few slots with the questions
		t.Fatal(err)
	}
	owner.want(409, "busy", "POST", "/ai/explain", explain)
	a.endTurn(owner.user.ID)
	a.as(auth.RoleDeveloper, mine.ID).want(200, "", "POST", "/ai/explain", explain)
	sent := claude.Requests()
	if got := sent[len(sent)-2].Messages; strings.Contains(got, "bananabread") || strings.Contains(got, "gingersnaps") {
		t.Errorf("owner's text: %s", got)
	}
	credentials, err := a.Box.SealJSON(jobs.DNSAccountLabel("ovh"), map[string]string{"endpoint": "ovh-eu", "application_key": "cinnamonroll7", "consumer_key": "applestrudel7"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.CreateDNSAccount(t.Context(), db.CreateDNSAccountParams{Name: "ovh", Provider: "ovh", CredentialsEnc: credentials}); err != nil {
		t.Fatal(err)
	}
	if m, err := a.knownSecrets(t.Context(), a.principal(owner.user.ID)); err != nil || m.Text("ovh-eu cinnamonroll7 applestrudel7") != "ovh-eu [secret] [secret]" {
		t.Errorf("DNS account: %v", err)
	}
	// Another site's secret stays unmarked, else a guess could be confirmed by watching it disappear.
	if got := sent[len(sent)-1].Messages; strings.Contains(got, "bananabread") || !strings.Contains(got, "gingersnaps") {
		t.Errorf("developer's text: %s", got)
	}
}
