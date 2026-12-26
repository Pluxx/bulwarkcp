package advisories

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestAffected(t *testing.T) {
	for _, c := range []struct {
		installed, constraint string
		hit                   bool
		fixedIn               string
	}{
		{"14.3.13", ">=14.0.0,<14.3.14|>=13.0.0,<13.4.42", true, "14.3.14"},
		{"14.3.14", ">=14.0.0,<14.3.14|>=13.0.0,<13.4.42", false, ""},
		{"v13.4.41", ">=14.0.0,<14.3.14 || >=13.0.0,<13.4.42", true, "13.4.42"},
		{"12.4.0", ">=14.0.0,<14.3.14|>=13.0.0,<13.4.42", false, ""},
		{"1.9", "<1.10", true, "1.10"},
		{"1.10.0", "<=1.9", false, ""},
		{"2.0.0-RC1", "<2.0.0", false, ""}, // Composer: it belongs to 2.0.0
		{"2.0.0-RC1", ">=2.0.0", true, ""},
		{"2.0.0-RC1", "<2.0.0-RC2", true, "2.0.0-RC2"},
		{"2.0.0-beta10", "<2.0.0-beta9", false, ""},
		{"1.0.0-p1", ">1.0.0", true, ""},
		{"1.0.0.0", "=1.0", true, ""},
		{"1.0.0", "1.0.1", false, ""},
		{"5.2.9", ">=5.1 <5.3", true, "5.3"},
		{"5.3.0", "> 5.1, < 5.3", false, ""},
		{"1.5.0", "1.0 - 2.0", true, ""},
		{"1.9.3", "1.*", true, ""},
		{"2.0.0", "1.*", false, ""},
		{"1.9.3", "^1.2", true, ""},
		{"0.3.0", "^0.2.1", false, ""},
		{"1.2.9", "~1.2.3", true, ""},
		{"1.3.0", "~1.2.3", false, ""},
		{"1.3.0", "*", true, ""},
		{"1.3.0", "<1.4,!=1.3", false, ""},
	} {
		v, _, _, err := parse(c.installed)
		if err != nil {
			t.Fatal(c.installed, err)
		}
		if hit, fixedIn, err := affected(v, c.constraint); err != nil || hit != c.hit || fixedIn != c.fixedIn {
			t.Errorf("%s in %q: %v %q %v", c.installed, c.constraint, hit, fixedIn, err)
		}
	}
	for _, bad := range []string{"dev-main", "", "1.x-dev", "abc", "1.2.3.4.5"} {
		if _, _, _, err := parse(bad); err == nil {
			t.Errorf("%q is a version", bad)
		}
	}
}

const fromPackagist = `"notification-url":"https://packagist.org/downloads/"`

func TestPackages(t *testing.T) {
	list := `{"name":"typo3/cms-core","version":"v14.3.13",` + fromPackagist + `},{"name":"acme/secret-project","version":"1.0.0"},
		{"name":"acme/mirror","version":"1.0.0","notification-url":"https://packagist.org.evil.example/downloads/"},{"name":"x/branch","version":"dev-main",` + fromPackagist + `},
		{"name":"../etc","version":"1.0.0",` + fromPackagist + `}`
	want := []Package{{"typo3/cms-core", "v14.3.13"}}
	for _, raw := range []string{`{"packages":[` + list + `],"dev":false}`, "[" + list + "]"} {
		if got, err := Packages([]byte(raw)); err != nil || !slices.Equal(got, want) {
			t.Errorf("%v %v", got, err)
		}
	}
	if _, err := Packages([]byte("<html>")); err == nil {
		t.Error("no JSON")
	}
}

func TestAskAndMatch(t *testing.T) {
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		asked = append(asked, r.PostForm["packages[]"]...)
		if !slices.Contains(r.PostForm["packages[]"], "typo3/cms-core") {
			_, _ = w.Write([]byte(`{"advisories":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"advisories":{"typo3/cms-core":[
			{"advisoryId":"PKSA-1","title":"Bad\u0000 thing","cve":null,"link":"javascript:alert(1)","affectedVersions":">=14.0.0,<14.3.14","severity":"HIGH"},
			{"advisoryId":"PKSA-2","title":"Old","link":"https://example.com/a","affectedVersions":"<13","severity":"low"},
			{"advisoryId":"PKSA-3","title":"Strange","affectedVersions":"everything before Easter"}]}}`))
	}))
	defer server.Close()
	names := []string{"typo3/cms-core"}
	for range perRequest {
		names = append(names, "a/b")
	}
	known, err := Client{Address: server.URL}.Ask(t.Context(), names)
	if err != nil || len(asked) != perRequest+1 {
		t.Fatal(len(asked), err)
	}
	holes, unclear := Match([]Package{{"typo3/cms-core", "14.3.13"}, {"a/b", "1.0"}}, known)
	want := Hole{Package: "typo3/cms-core", Version: "14.3.13", FixedIn: "14.3.14", ID: "PKSA-1", Title: "Bad thing", Severity: "high"}
	if unclear != 1 || !slices.Equal(holes, []Hole{want}) {
		t.Errorf("%d %+v", unclear, holes)
	}
}

func TestAskFails(t *testing.T) {
	for _, body := range []string{"", "<html>", `{}`, `{"advisories":{"a/b":"x"}}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		if _, err := (Client{Address: server.URL}).Ask(t.Context(), []string{"a/b"}); err == nil || !strings.Contains(err.Error(), "packagist.org") {
			t.Errorf("%q: %v", body, err)
		}
		server.Close()
	}
}

func TestPackagesOfAnAttacker(t *testing.T) {
	entry := `{"name":"a/b","version":"1.0","notification-url":"https://packagist.org/downloads/"}`
	got, err := Packages([]byte(`{"x":[1,{"packages":2}],"packages":[` + strings.Repeat(entry+",", 9000) + `{}]}`))
	if err != nil || len(got) != 1 {
		t.Errorf("%d packages, %v", len(got), err)
	}
	if got, err := projects([]byte("[" + strings.Repeat("{},", 100_000) + "{}]")); err != nil || len(got) != maxEntries {
		t.Errorf("%d entries, %v", len(got), err)
	}
	if _, err := Packages([]byte(`{"packages":[0,0]}`)); err == nil {
		t.Error("takes numbers")
	}
	known := map[string][]Advisory{"a/b": slices.Repeat([]Advisory{{Affected: "<2.0"}}, 1000)}
	if holes, _ := Match([]Package{{"a/b", "1.0"}}, known); len(holes) != maxHoles {
		t.Errorf("%d holes", len(holes))
	}
	if _, _, _, err := parse("1.0+TEXT_FOR_THE_AI"); err == nil {
		t.Error("takes any text")
	}
}
