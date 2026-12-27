package jobs

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/store/db"
)

func gitOf(t *testing.T, d *Deps, site db.Site, repository, ref, shared string) db.GitDeploy {
	t.Helper()
	err := d.Store.SaveGitDeploy(t.Context(), db.SaveGitDeployParams{SiteID: site.ID, Repository: repository, Ref: ref, Build: "[]", Shared: shared, Keep: 1, WebhookEnc: []byte{}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := d.Store.GetGitDeploy(t.Context(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func previewOf(t *testing.T, d *Deps, parent db.Site, name string, pushed int64) db.Site {
	t.Helper()
	site := staticSite(t, d, name)
	if err := d.Store.AddPreview(t.Context(), db.AddPreviewParams{SiteID: site.ID, ParentID: parent.ID, Branch: name, PasswordEnc: []byte{}, PushedAt: pushed}); err != nil {
		t.Fatal(err)
	}
	return site
}

// The key of another site opens private repositories, so it counts only for a preview and only for the repository of its original.
func TestKeySite(t *testing.T) {
	d := newDeps(t)
	const repository = "git@github.com:a/b.git"
	shop, other, bare := staticSite(t, d, "shop"), staticSite(t, d, "other"), staticSite(t, d, "bare")
	gitOf(t, d, shop, repository, "main", "[]")
	preview := previewOf(t, d, shop, "shopdev", 1)
	orphan := previewOf(t, d, bare, "baredev", 1) // its original has no Git settings
	for name, c := range map[string]struct {
		deploy db.GitDeploy
		want   string
	}{
		"preview":             {gitOf(t, d, preview, repository, "shopdev", "[]"), "shop"},
		"no preview":          {gitOf(t, d, other, repository, "dev", "[]"), ""},
		"original itself":     {db.GitDeploy{SiteID: shop.ID, Repository: repository}, ""},
		"another repository":  {db.GitDeploy{SiteID: preview.ID, Repository: "git@github.com:a/secret.git"}, ""},
		"original without it": {gitOf(t, d, orphan, repository, "dev", "[]"), ""},
	} {
		if got, err := KeySite(t.Context(), d.Store.Queries, c.deploy); err != nil || got != c.want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	f := &fakeReleases{}
	startReleases(t, d, f)
	for site, want := range map[int64][2]string{preview.ID: {"shop", "refs/heads/shopdev"}, other.ID: {"", "dev"}} {
		f.deploys = nil
		if err := deploy(t.Context(), &Run{Deps: d}, SiteArgs{SiteID: site}); err != nil || len(f.deploys) != 1 || f.deploys[0].KeyOf != want[0] || f.deploys[0].Ref != want[1] {
			t.Errorf("site %d: %+v %v", site, f.deploys, err)
		}
	}
}

func TestPreviewVariable(t *testing.T) {
	old := DatabaseAccess{"shop", "shop", "old+pass"}
	blank, swapped := []DatabaseSwap{{From: old}}, []DatabaseSwap{{From: old, To: DatabaseAccess{"dev", "dev", "newpass"}}}
	const gone = "-"
	for in, want := range map[string]struct{ none, own string }{
		"APP_ENV=prod":                {"prod", "prod"},
		"APP_SECRET=x":                {"x", "x"},
		"EMPTY=":                      {"", ""},
		"FEEDBACK_URL=https://x.test": {"https://x.test", "https://x.test"},
		"DB_DATABASE=shop":            {gone, "dev"},
		"DB_PASSWORD=old+pass":        {gone, "newpass"},
		"ANYTHING=old+pass":           {gone, "newpass"},
		"DATABASE_URL=mysql://shop:old%2Bpass@h/shop":        {gone, gone},
		"DATABASE_URL=mysql://u:p@db.example.com/live":       {gone, gone},
		"REPORTS=postgresql+asyncpg://u:p@db.example.com/x":  {gone, gone},
		"DSN=mysql:host=db.example.com;dbname=live":          {gone, gone},
		"EXTERNAL_DB_PASSWORD=other":                         {gone, gone},
		"PGPASSWORD=other":                                   {gone, gone},
		"MONGODB_URI=mongodb+srv://u:p@cluster.example.com/": {gone, gone},
		"DB_HOST=127.0.0.1":                                  {gone, "127.0.0.1"},
		"SENTRY_DSN=https://abc@sentry.example.com/1":        {"https://abc@sentry.example.com/1", "https://abc@sentry.example.com/1"},
		"MESSENGER_TRANSPORT_DSN=doctrine://default":         {"doctrine://default", "doctrine://default"},
		"FEEDBACK_KEY=x":                                     {"x", "x"},
		// The same name of a database, but on another server.
		"DATABASE_URL=mysql://u:p@db.example.com/shop":                             {gone, gone},
		"TWO=mysql://shop:old+pass@h/shop,mysql://u:p@h2/x":                        {gone, gone},
		"X=sqlserver://db.example.com;user=u;password=p":                           {gone, gone},
		"X=postgresql+psycopg2://u:p@db.example.com/x":                             {gone, gone},
		"X=prisma://db.example.com/?api_key=p":                                     {gone, gone},
		"X=psql://u:p@db.example.com/x":                                            {gone, gone},
		"X=cockroachdb://u:p@db.example.com/x":                                     {gone, gone},
		"X=oracle://u:p@db.example.com/x":                                          {gone, gone},
		"X=oci8://u:p@db.example.com/x":                                            {gone, gone},
		"X=libsql://db.example.com?authToken=p":                                    {gone, gone},
		"X=jdbc:postgresql://db.example.com/x?password=p":                          {gone, gone},
		"X=Server=db.example.com;Database=x;Pwd=p":                                 {gone, gone},
		"X=host=db.example.com dbname=x password=p":                                {gone, gone},
		`X={"client":"pg","connection":{"host":"h","password":"p"}}`:               {gone, gone},
		`KNEX_CONNECTION={"host":"h","user":"shop","password":"p"}`:                {gone, gone},
		`KNEX_CONNECTION={"host":"localhost","user":"shop","password":"old+pass"}`: {gone, `{"host":"localhost","user":"dev","password":"newpass"}`},
		"DATABASE_DSN=host=h;password=p":                                           {gone, gone},
		"DB_PW=p":                                                                  {gone, gone},
		"DBPASS=p":                                                                 {gone, gone},
		"DBPASSWORD=p":                                                             {gone, gone},
		"TYPEORM_PASSWORD=p":                                                       {gone, gone},
		"MYSQLPASSWORD=p":                                                          {gone, gone},
		"SQL_PASSWORD=p":                                                           {gone, gone},
		"TURSO_AUTH_TOKEN=p":                                                       {gone, gone},
		"MYSQL_PWD=old+pass":                                                       {gone, "newpass"},
	} {
		name, value, _ := strings.Cut(in, "=")
		for _, c := range []struct {
			swaps []DatabaseSwap
			own   bool
			want  string
		}{{blank, false, want.none}, {swapped, true, want.own}} {
			got, ok := PreviewVariable(name, value, c.swaps, c.own)
			if !ok {
				got = gone
			}
			if got != c.want {
				t.Errorf("%s, own database %v: %q, want %q", in, c.own, got, c.want)
			}
			if strings.Contains(got, old.Password) {
				t.Errorf("%s: the password of the original is in %q", in, got)
			}
		}
	}
}

func TestPreviewGetsConfigWithoutTheLiveDatabase(t *testing.T) {
	d := newDeps(t)
	f := startSites(t, d)
	shop := staticSite(t, d, "shop")
	old, err := AddDatabase(t.Context(), d.Store.Queries, d.Box, shop.ID, "mariadb", "shop")
	if err != nil {
		t.Fatal(err)
	}
	password, _ := DatabasePassword(d.Box, old)
	preview := previewOf(t, d, shop, "shopdev", 1)
	gitOf(t, d, preview, "https://github.com/a/b", "dev", `[".env","public/uploads","wp-config.php"]`)
	env := "# settings\nAPP_ENV=prod\nexport DB_PASSWORD=" + password + "\n#OLD=" + password + "\n"
	f.files["shop"] = map[string]string{"shared/.env": env, "shared/wp-config.php": "define('DB_PASSWORD', '" + password + "');", "shared/public/uploads/a.jpg": "x", ".env": env}
	f.files["shopdev"] = map[string]string{}

	if err := fillPreview(t.Context(), &Run{Deps: d}, PreviewArgs{SiteID: preview.ID, FromID: shop.ID}); err != nil {
		t.Fatal(err)
	}
	for name, text := range f.files["shopdev"] {
		if strings.Contains(text, password) {
			t.Errorf("%s leads to the live database: %q", name, text)
		}
	}
	if got := f.files["shopdev"]["shared/.env"]; !strings.Contains(got, "APP_ENV=prod\n") || strings.Contains(got, "\nexport DB_PASSWORD") {
		t.Errorf(".env of the preview: %q", got)
	}
	if _, ok := f.files["shopdev"]["shared/public/uploads/a.jpg"]; ok {
		t.Error("uploads came along")
	}
	if f.files["shop"]["shared/.env"] != env {
		t.Error("the original changed")
	}
	if got, err := d.Store.GetSite(t.Context(), preview.ID); err != nil || got.State != "active" {
		t.Errorf("state: %s %v", got.State, err)
	}
}

func TestPreviewsExpire(t *testing.T) {
	d := newDeps(t)
	now := time.Now()
	shop, gone := staticSite(t, d, "shop"), staticSite(t, d, "gone")
	gitOf(t, d, shop, "https://github.com/a/b", "main", "[]")
	settings := `{"enabled":true,"domain":"p.test","keep_days":3,"max":5,"databases":false}`
	if err := d.Store.SetDeployOptions(t.Context(), db.SetDeployOptionsParams{Previews: settings, SiteID: shop.ID}); err != nil {
		t.Fatal(err)
	}
	if err := SetSiteState(t.Context(), d, gone.ID, "trashed", ""); err != nil {
		t.Fatal(err)
	}
	due := map[int64]bool{
		previewOf(t, d, shop, "fresh", now.AddDate(0, 0, -2).Unix()).ID: false,
		previewOf(t, d, shop, "stale", now.AddDate(0, 0, -4).Unix()).ID: true,
		previewOf(t, d, gone, "orphan", now.Unix()).ID:                  true,
	}
	for range 2 { // the second round finds the jobs of the first one
		if err := expirePreviews(t.Context(), d); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range due {
		open, err := d.Store.OpenJobsOfSite(t.Context(), &id)
		if err != nil {
			t.Fatal(err)
		}
		kinds := []string{}
		for _, j := range open {
			kinds = append(kinds, j.Kind)
		}
		if n := len(kinds); want && n != 2 || !want && n != 0 {
			t.Errorf("site %d: jobs %q", id, kinds)
		}
	}
	if open, err := d.Store.OpenJobsOfSite(t.Context(), &shop.ID); err != nil || len(open) != 0 {
		t.Errorf("the original: %+v %v", open, err)
	}
}

// The marks outlive the previews, or deleting a branch would make room for the next one.
func TestWeeklyLimits(t *testing.T) {
	d := newDeps(t)
	now := time.Now()
	take := func(site int64, at time.Time) bool {
		t.Helper()
		ok, err := RoomForNewPreview(t.Context(), d.Store.Queries, site, 1, at)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for i := range previewsPerSlot {
		if !take(1, now.Add(time.Duration(i)*time.Hour)) {
			t.Fatalf("no. %d is refused", i+1)
		}
	}
	if take(1, now.Add(24*time.Hour)) || !take(2, now) {
		t.Error("the limit has to hold, and only for its site")
	}
	if !take(1, now.Add(week+time.Minute)) || take(1, now.Add(week+2*time.Minute)) {
		t.Error("after a week the oldest one makes room")
	}
	shop := staticSite(t, d, "shop")
	for _, step := range duringPurge {
		if err := step(t.Context(), &Run{Deps: d}, shop); err != nil {
			t.Fatal(err)
		}
	}
	if !take(shop.ID, now) {
		t.Error("the marks of a purged site are left")
	}
}

func TestPreviewCertificatesAreLimited(t *testing.T) {
	d := newDeps(t)
	before := DNS
	t.Cleanup(func() { DNS = before })
	here := []netip.Addr{netip.MustParseAddr("8.8.8.8")}
	DNS = acme.Checker{Resolver: fixedDNS("8.8.8.8"), Local: func() ([]netip.Addr, error) { return here, nil }}
	shop := staticSite(t, d, "shop")
	for i := range previewCertificates + 2 {
		site := previewOf(t, d, shop, fmt.Sprintf("shop%d", i), 1)
		if _, err := d.Store.DB.ExecContext(t.Context(), "UPDATE sites SET config = replace(config, '.test', '.example.com'), parent_id = ? WHERE id = ?", shop.ID, site.ID); err != nil {
			t.Fatal(err)
		}
		if err := previewCertificate(t.Context(), &Run{Deps: d}, site.ID); err != nil {
			t.Fatal(err)
		}
		if site, _ = d.Store.GetSite(t.Context(), site.ID); (site.CertificateID != nil) != (i < previewCertificates) {
			t.Errorf("no. %d: certificate %v", i+1, site.CertificateID)
		}
	}
	if _, err := d.Store.OpenAlert(t.Context(), previewCertificateAlertKey(shop.ID)); err != nil {
		t.Errorf("nobody hears of it: %v", err)
	}
}

func TestPreviewSettings(t *testing.T) {
	if s, err := PreviewSettings(db.GitDeploy{}); err != nil || s.Enabled || s.KeepDays != 14 || s.Max != 5 {
		t.Errorf("defaults: %+v %v", s, err)
	}
	if _, err := PreviewSettings(db.GitDeploy{Previews: "{"}); err == nil {
		t.Error("broken settings pass")
	}
	if got := PreviewEnd(0, apigen.PreviewSettings{KeepDays: 2}); got != 2*86400 {
		t.Errorf("end: %d", got)
	}
}

// Previews share the wildcard of an owner. Purging the last site with an ACME certificate deletes it otherwise.
func TestPurgedPreviewKeepsTheWildcard(t *testing.T) {
	for name, c := range map[string]struct {
		domain  string
		preview bool
		// before runs ahead of the purge and may take the row of the preview away.
		before  func(t *testing.T, d *Deps, parent, site db.Site) error
		deleted bool
	}{
		"last preview, deleted by a person": {domain: "*.p.test", preview: true},
		"last preview, branch deleted": {domain: "*.p.test", preview: true, before: func(t *testing.T, d *Deps, _, site db.Site) error {
			return RemovePreview(t.Context(), d.Store.Queries, d.Box, site.ID, "webhook")
		}},
		"branch pushed again": {domain: "*.p.test", preview: true, before: func(t *testing.T, d *Deps, _, site db.Site) error {
			return ForgetPreview(t.Context(), d.Store.Queries, site.ID)
		}},
		"in the trash while the original is purged": {domain: "*.p.test", preview: true, before: func(t *testing.T, d *Deps, parent, site db.Site) error {
			if err := SetSiteState(t.Context(), d, site.ID, "trashed", ""); err != nil {
				return err
			}
			for _, step := range duringPurge {
				if err := step(t.Context(), &Run{Deps: d}, parent); err != nil {
					return err
				}
			}
			return d.Store.DeleteSite(t.Context(), parent.ID) // takes the rows of its previews along
		}},
		"own certificate of a preview":     {domain: "dev.p.test", preview: true, deleted: true},
		"ordinary site with a wildcard":    {domain: "*.p.test", deleted: true},
		"ordinary site with a single name": {domain: "dev.p.test", deleted: true},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDeps(t)
			startReleases(t, d, &fakeReleases{})
			parent := staticSite(t, d, "shop")
			site := staticSite(t, d, "shopdev")
			if c.preview {
				if err := d.Store.AddPreview(t.Context(), db.AddPreviewParams{SiteID: site.ID, ParentID: parent.ID, Branch: "dev", PasswordEnc: []byte{}, PushedAt: 1}); err != nil {
					t.Fatal(err)
				}
			}
			cert, err := NewACMECertificate(t.Context(), d.Store.Queries, []string{c.domain}, acme.HTTP01, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.Store.SetSiteCertificate(t.Context(), db.SetSiteCertificateParams{CertificateID: &cert.ID, ID: site.ID}); err != nil {
				t.Fatal(err)
			}
			if c.before != nil {
				if err := c.before(t, d, parent, site); err != nil {
					t.Fatal(err)
				}
			}
			if site, err = d.Store.GetSite(t.Context(), site.ID); err != nil {
				t.Fatal(err)
			}
			for _, step := range duringPurge {
				if err := step(t.Context(), &Run{Deps: d}, site); err != nil {
					t.Fatal(err)
				}
			}
			var n int
			if err := d.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM jobs WHERE kind = 'certificate.delete'").Scan(&n); err != nil {
				t.Fatal(err)
			}
			if (n == 1) != c.deleted || n > 1 {
				t.Errorf("%d jobs delete the certificate", n)
			}
		})
	}
}

func TestWildcardForAPreview(t *testing.T) {
	d := newDeps(t)
	now := time.Now()
	add := func(name, domain string, ends time.Time) {
		t.Helper()
		_, err := d.Store.DB.ExecContext(t.Context(), "INSERT INTO certificates (name, domains, kind, not_after, created_at) VALUES (?, ?, 'custom', ?, 1)", name, `["`+domain+`"]`, ends.Unix())
		if err != nil {
			t.Fatal(err)
		}
	}
	add("expired", "*.p.test", now.Add(-time.Hour))
	add("single", "dev.p.test", now.Add(time.Hour))
	add("other", "*.q.test", now.Add(time.Hour))
	if got, err := wildcardFor(t.Context(), d.Store.Queries, "dev.p.test", now); err != nil || got != nil {
		t.Fatalf("took %+v %v", got, err)
	}
	add("short", "*.p.test", now.Add(time.Hour))
	add("long", "*.p.test", now.Add(48*time.Hour))
	if got, err := wildcardFor(t.Context(), d.Store.Queries, "dev.p.test", now); err != nil || got == nil || got.Name != "long" {
		t.Errorf("took %+v %v", got, err)
	}
	if got, err := wildcardFor(t.Context(), d.Store.Queries, "a.dev.p.test", now); err != nil || got != nil {
		t.Errorf("a wildcard covers one level only: %+v %v", got, err)
	}
}

func TestPreviewConfigWithTwoDatabases(t *testing.T) {
	swaps := []DatabaseSwap{{From: DatabaseAccess{"shop", "shop", "oldpass"}, To: DatabaseAccess{"dev", "dev", "newpass"}}}
	const known = "define( 'DB_NAME', 'shop' );\ndefine( 'DB_PASSWORD', 'oldpass' );\n"
	for name, c := range map[string]struct {
		text string
		ok   bool
	}{
		"one database":      {known + "define('AUTH_KEY', 'x');\ndefine('WPMS_SMTP_PASS', 'x');\ndefine('DB_HOST', getenv('DB_HOST'));", true},
		"from variables":    {known + "$db['password'] = getenv('OTHER');", true},
		"second constant":   {known + "define('OTHER_DB_PASSWORD', 'live');", false},
		"second array":      {known + "$databases['x']['y'] = array('host' => 'h', \"password\" => 'live');", false},
		"second address":    {known + "$url = 'mysql://u:live@db.example.com/x';", false},
		"second PDO":        {known + "new PDO('pgsql:host=h;password=live');", false},
		"nothing the panel": {"define('DB_PASSWORD', 'live');", false},
	} {
		next, _, ok := previewConfig("wp-config.php", c.text, swaps, true)
		if ok != c.ok || strings.Contains(next, "oldpass") {
			t.Errorf("%s: %v %q", name, ok, next)
		}
	}
	next, dropped, _ := previewConfig(".env", "#OLD_PASSWORD=live\nDB_PASSWORD=oldpass\nDB2_PASSWORD=live\n", swaps, true)
	if strings.Contains(next, "live\n") || !strings.Contains(next, "DB_PASSWORD=newpass\n") || len(dropped) != 1 {
		t.Errorf(".env: %q %q", next, dropped)
	}
}

func TestPreviewCommandAndSnippet(t *testing.T) {
	old := DatabaseAccess{"shop", "shop", "oldpass"}
	blank, swapped := []DatabaseSwap{{From: old}}, []DatabaseSwap{{From: old, To: DatabaseAccess{"dev", "dev", "newpass"}}}
	for command, want := range map[string]struct{ none, own string }{
		"node server.js --port 3000":              {"node server.js --port 3000", "node server.js --port 3000"},
		"node x.js --db-password=oldpass":         {"", "node x.js --db-password=newpass"},
		"node x.js --db-password oldpass":         {"", "node x.js --db-password newpass"},
		"node x.js --db-password live":            {"", ""},
		"node x.js mysql://u:live@h/x":            {"", ""},
		"node x.js --url=mysql://u:live@h/shop":   {"", ""},
		"env DATABASE_URL=pgsql://shop:oldpass@h": {"", "env DATABASE_URL=pgsql://dev:newpass@h"},
	} {
		none, _ := PreviewCommand(strings.Fields(command), blank, false)
		own, _ := PreviewCommand(strings.Fields(command), swapped, true)
		if strings.Join(none, " ") != want.none || strings.Join(own, " ") != want.own {
			t.Errorf("%s: %q %q", command, none, own)
		}
	}
	const rules = "location ~ \\.sql$ { deny all; }\nadd_header X-Frame-Options DENY;\n"
	for text, want := range map[string]struct{ none, own string }{
		"":    {"", ""},
		rules: {rules, rules},
		rules + "fastcgi_param DB_PASSWORD oldpass;\n":               {"", rules + "fastcgi_param DB_PASSWORD newpass;\n"},
		rules + "fastcgi_param DB_PASSWORD live;\n":                  {"", ""},
		rules + "fastcgi_param X \"mysql://u:live@h/x\";\n":          {"", ""},
		"location / { fastcgi_param DB_PASSWORD live; }\n":           {"", ""},
		"location / { fastcgi_param X mysql://u:live@h/x; }\n":       {"", ""},
		"location / { fastcgi_param DB_PASSWORD oldpass; }\n" + "\n": {"", "location / { fastcgi_param DB_PASSWORD newpass; }\n" + "\n"},
	} {
		none, _ := PreviewSnippet(text, blank, false)
		own, _ := PreviewSnippet(text, swapped, true)
		if ok := own == want.own; !ok {
			t.Errorf("%q with databases: %q", text, own)
		}
		if _, ok := PreviewSnippet(text, blank, false); ok != (none == text && want.none == text) {
			t.Errorf("%q without: %q %v", text, none, ok)
		}
	}
}
