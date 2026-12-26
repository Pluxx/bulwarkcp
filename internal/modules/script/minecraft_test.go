package script

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/modules"
	"bulwarkcp/internal/recipes"
	files "bulwarkcp/recipes"
)

// modrinth answers like api.modrinth.com did on 2026-12-26, with the fields that the module reads and a few others.
type modrinth struct {
	releases []string
	versions []release
}

type release struct {
	ID       string           `json:"id"`
	Project  string           `json:"project_id"`
	Number   string           `json:"version_number"`
	Type     string           `json:"version_type"`
	Date     string           `json:"date_published"`
	Games    []string         `json:"game_versions"`
	Loaders  []string         `json:"loaders"`
	Needs    []map[string]any `json:"dependencies"`
	Where    string           `json:"environment"`
	Status   string           `json:"status"`
	Download int              `json:"downloads"`
}

func needs(kind, project string) map[string]any {
	return map[string]any{"dependency_type": kind, "project_id": project, "version_id": nil, "file_name": nil}
}

const (
	mapper, library, core = "Mapper01", "Library1", "CoreLib1"
	clash, client, tester = "ClashMod", "ClientOn", "TestOnly"
	world                 = "WorldGen"
)

func newModrinth() *modrinth {
	fabric := []string{"fabric"}
	v := func(id, project, number, date string, games []string, deps ...map[string]any) release {
		return release{ID: id, Project: project, Number: number, Type: "release", Date: date, Games: games, Loaders: fabric, Needs: append([]map[string]any{}, deps...), Where: "client_or_server", Status: "listed"}
	}
	old, both := []string{"1.21.4"}, []string{"1.21.4", "1.21.5"}
	m := &modrinth{releases: []string{"1.21.5", "1.21.4", "1.21.1"}, versions: []release{
		v("mapper10", mapper, "1.0", "2025-01-01T00:00:00Z", old, needs("required", library), needs("optional", tester)),
		v("library1", library, "2.0", "2025-01-01T00:00:00Z", both, needs("required", core)),
		v("corelib1", core, "3.0", "2025-01-01T00:00:00Z", old),
		v("clash100", clash, "1.0", "2025-01-01T00:00:00Z", old, needs("incompatible", mapper)),
		v("client10", client, "1.0", "2025-01-01T00:00:00Z", old),
		v("tester10", tester, "0.1", "2025-01-01T00:00:00Z", old),
		v("world100", world, "5.0", "2025-01-01T00:00:00Z", both),
		v("worldmod", world, "5.0", "2025-01-02T00:00:00Z", both),
	}}
	m.versions[4].Where, m.versions[5].Type, m.versions[6].Loaders = "client_only", "beta", []string{"datapack"}
	return m
}

func (m *modrinth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var ids, loaders, games []string
	_ = json.Unmarshal([]byte(q.Get("ids")), &ids)
	_ = json.Unmarshal([]byte(q.Get("loaders")), &loaders)
	_ = json.Unmarshal([]byte(q.Get("game_versions")), &games)
	path := strings.TrimPrefix(r.URL.Path, "/v2")
	switch {
	case path == "/tag/game_version":
		out := []map[string]any{{"version": "25w01a", "version_type": "snapshot", "major": false}}
		for _, v := range m.releases {
			out = append(out, map[string]any{"version": v, "version_type": "release", "major": true})
		}
		reply(w, out)
	case path == "/projects":
		out := []map[string]any{}
		for _, id := range ids {
			if len(m.find([]string{id}, nil, nil)) > 0 {
				out = append(out, map[string]any{"id": id, "title": "The " + id, "body": "long text", "project_type": "mod"})
			}
		}
		reply(w, out)
	case path == "/versions":
		reply(w, slices.DeleteFunc(slices.Clone(m.versions), func(v release) bool { return !slices.Contains(ids, v.ID) }))
	case path == "/search":
		reply(w, m.search(q.Get("facets")))
	case strings.HasPrefix(path, "/project/") && strings.HasSuffix(path, "/version"):
		found := m.find([]string{strings.Split(path, "/")[2]}, loaders, games)
		if len(found) == 0 && len(m.find([]string{strings.Split(path, "/")[2]}, nil, nil)) == 0 {
			http.NotFound(w, r)
			return
		}
		reply(w, found)
	default:
		http.NotFound(w, r)
	}
}

func reply(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }

func common(a, b []string) bool {
	return b == nil || slices.ContainsFunc(a, func(s string) bool { return slices.Contains(b, s) })
}

// find returns the newest first, like the real one.
func (m *modrinth) find(projects, loaders, games []string) []release {
	out := []release{}
	for _, v := range slices.Backward(m.versions) {
		if common([]string{v.Project}, projects) && common(v.Loaders, loaders) && common(v.Games, games) {
			out = append(out, v)
		}
	}
	return out
}

func (m *modrinth) search(facets string) map[string]any {
	var groups [][]string
	_ = json.Unmarshal([]byte(facets), &groups)
	want := map[string][]string{}
	for _, group := range groups {
		for _, f := range group {
			name, value, _ := strings.Cut(f, ":")
			want[name] = append(want[name], value)
		}
	}
	hits, seen := []map[string]any{}, map[string]bool{}
	for _, v := range m.find(want["project_id"], want["categories"], want["versions"]) {
		if !seen[v.Project] {
			seen[v.Project] = true
			hits = append(hits, map[string]any{"project_id": v.Project, "title": "The \u202e" + v.Project, "description": strings.Repeat("ä", 900), "downloads": 5, "latest_version": v.ID})
		}
	}
	return map[string]any{"hits": hits, "total_hits": 50}
}

// server is a stack that takes over each change, the way the panel does.
type server struct {
	t      *testing.T
	runner Runner
	script string
	recipe recipes.Recipe
	req    modules.Request
	env    map[string]string
}

func newServer(t *testing.T, m http.Handler, kind, version string) *server {
	t.Helper()
	text, err := os.ReadFile("../../../modules/minecraft-mods.star")
	if err != nil {
		t.Fatal(err)
	}
	header, err := modules.ParseHeader(string(text))
	if err != nil {
		t.Fatal(err)
	}
	list, err := recipes.Load(files.Files)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(r recipes.Recipe) bool { return r.ID == header.Recipes[0] })
	s := &server{t: t, runner: web(t, m.ServeHTTP), script: string(text), recipe: list[i]}
	s.req = modules.Request{
		Protocol: modules.Version, Script: s.script, Hosts: header.Hosts,
		Context: modules.Context{Language: "en", Recipe: list[i].ID, Fields: map[string]string{"type": kind, "version": version}},
	}
	return s
}

func (s *server) ask(action string, args ...string) modules.Answer {
	s.t.Helper()
	req := s.req
	req.Call, req.Action, req.Args = modules.CallAction, action, map[string]string{}
	if action == "" {
		req.Call = modules.CallPage
	}
	for i := 0; i < len(args); i += 2 {
		req.Args[args[i]] = args[i+1]
	}
	if err := req.Check(); err != nil {
		s.t.Fatal(err)
	}
	return s.runner.Run(s.t.Context(), &req)
}

// do expects a change that comes out twice, applies it and returns it.
func (s *server) do(action string, args ...string) modules.Change {
	s.t.Helper()
	a, again := s.ask(action, args...), s.ask(action, args...)
	if a.Change == nil {
		s.t.Fatalf("%s %v: no change: %+v, %+v", action, args, a.Failure, a.Blocks)
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(again)
	if string(x) != string(y) {
		s.t.Errorf("%s: two answers differ:\n%s\n%s", action, x, y)
	}
	c := *a.Change
	if err := s.recipe.CheckChange(c.Fields, c.Env); err != nil {
		s.t.Errorf("%s: the recipe refuses it: %v", action, err)
	}
	if v := c.Fields["version"]; v != "" {
		s.req.Context.Fields["version"] = v
	}
	s.env, s.req.Context.Notes = c.Env, c.Notes
	return c
}

func (s *server) has(want string) {
	s.t.Helper()
	if got := s.env["MODRINTH_PROJECTS"]; got != want {
		s.t.Errorf("mods %q, want %q", got, want)
	}
}

func contains(t *testing.T, what string, a any, parts ...string) {
	t.Helper()
	raw, _ := json.Marshal(a)
	for _, part := range parts {
		if !strings.Contains(string(raw), part) {
			t.Errorf("%s: no %q in %s", what, part, raw)
		}
	}
}

func TestMinecraftAddAndRemove(t *testing.T) {
	s := newServer(t, newModrinth(), "FABRIC", "1.21.4")
	contains(t, "empty page", s.ask("").Blocks, "Nothing installed yet", `"action":"search"`, `"datapack"`)
	found := s.ask("search", "q", "map", "kind", "mod")
	contains(t, "search", found.Blocks, "The Mapper01", `"action":"add","args":{"kind":"mod","project":"Mapper01"}`, `"offset":"20"`, "https://modrinth.com/project/Mapper01")

	c := s.do("add", "project", mapper, "kind", "mod")
	s.has("Mapper01:mapper10,Library1:library1,CoreLib1:corelib1") // with what the library needs
	contains(t, "add", c.Lines, "New: The Mapper01 1.0", "The Library1 2.0, needed by The Mapper01", "needed by The Library1")
	if s.env["MODRINTH_DOWNLOAD_DEPENDENCIES"] != "none" {
		t.Errorf("env %v", s.env)
	}
	contains(t, "page", s.ask("").Blocks, "Needed by The Mapper01", `"action":"updates"`)
	contains(t, "search again", s.ask("search", "kind", "mod").Blocks, `"note":"Installed"`)

	contains(t, "clash", s.ask("add", "project", clash, "kind", "mod").Failure, "refused", "don't work together")
	contains(t, "client only", s.ask("add", "project", client, "kind", "mod").Failure, "refused", "no version for Fabric 1.21.4 that runs on a server")
	contains(t, "twice", s.ask("add", "project", mapper, "kind", "mod").Failure, "already installed")
	contains(t, "unknown", s.ask("add", "project", "Unknown1", "kind", "mod").Failure, "does not exist")
	contains(t, "test version", s.do("add", "project", tester, "kind", "mod").Warnings, "test version (beta)")
	s.do("add", "project", world, "kind", "datapack")
	s.has("Mapper01:mapper10,Library1:library1,CoreLib1:corelib1,TestOnly:tester10,datapack:WorldGen:world100")

	contains(t, "needed", s.ask("remove", "project", library).Change.Warnings, "Without The Library1", "The Mapper01")
	contains(t, "remove", s.do("remove", "project", mapper).Lines, "Removed: The Mapper01", "The CoreLib1, because nothing needs it")
	s.has("TestOnly:tester10,datapack:WorldGen:world100")
	s.do("remove", "project", tester)
	s.do("remove", "project", world)
	if v, set := s.env["MODRINTH_PROJECTS"]; !set || v != "" {
		t.Errorf("the last one is gone, but the variable is %q (%v)", v, set)
	}
	contains(t, "gone", s.ask("remove", "project", mapper).Failure, "not in the list")
}

func TestMinecraftUpdates(t *testing.T) {
	m := newModrinth()
	s := newServer(t, m, "FABRIC", "1.21.4")
	s.do("add", "project", mapper, "kind", "mod")
	s.do("add", "project", tester, "kind", "mod")
	contains(t, "nothing new", s.ask("updates").Blocks, "up to date")
	contains(t, "nothing to do", s.ask("update").Failure, "up to date")

	newer := m.versions[0]
	newer.ID, newer.Number, newer.Date, newer.Needs = "mapper11", "1.1", "2025-02-01T00:00:00Z", []map[string]any{needs("required", core)}
	beta := newer
	beta.ID, beta.Type, beta.Date = "mapper12", "beta", "2025-03-01T00:00:00Z"
	outdated := m.versions[5] // a release that is older than the test version
	outdated.ID, outdated.Type, outdated.Date = "tester09", "release", "2024-01-01T00:00:00Z"
	m.versions = append(m.versions, newer, beta, outdated)

	raw, _ := json.Marshal(s.ask("updates").Blocks)
	if !strings.Contains(string(raw), "1.1") || strings.Contains(string(raw), "The TestOnly") {
		t.Errorf("updates %s", raw)
	}
	c := s.do("update", "project", mapper)
	s.has("Mapper01:mapper11,CoreLib1:corelib1,TestOnly:tester10")
	contains(t, "update", c.Lines, "The Mapper01: 1.0 → 1.1", "The Library1, because nothing needs it")
}

func TestMinecraftVersions(t *testing.T) {
	m := newModrinth()
	s := newServer(t, m, "FABRIC", "LATEST")
	contains(t, "LATEST", s.ask("").Blocks, "LATEST", "going back can destroy it", `"action":"versions"`)
	contains(t, "not yet", s.ask("add", "project", mapper).Failure, "fixed Minecraft version first")
	contains(t, "proposal", s.ask("versions").Blocks, `"value":"1.21.5","options":[{"value":"1.21.5"`)
	contains(t, "older than the newest", s.ask("version", "version", "1.21.4").Change.Warnings, "can't convert a world back")
	contains(t, "no release", s.ask("version", "version", "25w01a").Failure, "not a release")

	c := s.do("version", "version", "1.21.5")
	if c.Fields["version"] != "1.21.5" || strings.Contains(strings.Join(c.Warnings, ""), "back:") {
		t.Errorf("fixing the newest version: %+v", c)
	}
	contains(t, "down", s.do("version", "version", "1.21.4").Warnings, "can't convert a world back")
	if len(s.env) == 0 {
		t.Error("the list is not set")
	}

	s.do("add", "project", mapper, "kind", "mod")
	s.do("add", "project", world, "kind", "datapack")
	up := s.ask("version", "version", "1.21.5")
	contains(t, "preview", up.Blocks, "Not everything has a version", "No version found", "Stays", `"missing":"drop"`, `"missing":"keep"`)
	kept := s.ask("version", "version", "1.21.5", "missing", "keep").Change
	contains(t, "keep", kept, "mapper10", "may not start")
	c = s.do("version", "version", "1.21.5", "missing", "drop")
	s.has("datapack:WorldGen:world100") // the library has no use without the map
	contains(t, "drop", c.Warnings, "so it is removed: The Mapper01, The CoreLib1")

	contains(t, "still the newest that the world has seen", s.ask("version", "version", "1.21.4").Change.Warnings, "can't convert")
	contains(t, "no change", s.ask("version", "version", "1.21.5").Failure, "already uses")

	s.req.Context.Fields["version"] = "1.21.1" // somebody has used the form of the app
	contains(t, "changed elsewhere", s.ask("").Blocks, "chosen for Minecraft 1.21.5, but the server is set to 1.21.1", `"version":"1.21.1"`)
}

func TestMinecraftTypes(t *testing.T) {
	s := newServer(t, newModrinth(), "VANILLA", "1.21.4")
	raw, _ := json.Marshal(s.ask("").Blocks)
	if !strings.Contains(string(raw), "Paper, Fabric, Forge or NeoForge") || strings.Contains(string(raw), `"name":"kind"`) {
		t.Errorf("Vanilla: %s", raw)
	}
	contains(t, "mod for Vanilla", s.ask("add", "project", mapper, "kind", "mod").Failure, "refused")
	s.do("add", "project", world, "kind", "datapack")

	s.req.Context.Fields["type"] = "FABRIC"
	s.do("add", "project", mapper, "kind", "mod")
	s.req.Context.Fields["type"] = "PAPER"
	contains(t, "other type", s.ask("").Blocks, "chosen for Fabric, but the server is Paper now", `"action":"clear"`)
	contains(t, "mod for Paper", s.ask("add", "project", tester, "kind", "mod").Failure, "no version for Paper")
	s.do("clear")
	s.has("datapack:WorldGen:world100")

	s.req.Context.Language = "de-AT"
	contains(t, "German", s.ask("").Blocks, "Minecraft-Version ändern", "Plugins")
	s.req.Context.Language = "fr"
	contains(t, "fallback", s.ask("").Blocks, "Change Minecraft version")
}

// Whatever a browser sends as arguments, the answer is a page, a change that the recipe allows, or a sentence.
func TestMinecraftHostileArguments(t *testing.T) {
	s := newServer(t, newModrinth(), "FABRIC", "1.21.4")
	s.do("add", "project", mapper, "kind", "mod")
	for _, action := range []string{"search", "add", "remove", "clear", "updates", "update", "versions", "version", "home", "nope"} {
		for _, bad := range []string{"", "../../user", "Mapper01/x", "Mapper0\n", "{0}", "%s", "ＭapperＯ１", `"]`, strings.Repeat("9", 2000)} {
			a := s.ask(action, "project", bad, "kind", bad, "version", bad, "q", bad, "offset", bad, "missing", bad)
			if a.Failure != nil && a.Failure.Code != "refused" {
				t.Errorf("%s with %.20q: %+v", action, bad, a.Failure)
			}
		}
	}
}

func TestMinecraftManyMods(t *testing.T) {
	m := &modrinth{releases: []string{"1.21.5", "1.21.4"}}
	mods := []map[string]any{}
	for i := range 150 {
		id := "Mod" + string(rune('A'+i/26)) + string(rune('A'+i%26)) + "000"
		m.versions = append(m.versions, release{ID: id, Project: id, Number: "2", Type: "release", Date: "2025-01-01T00:00:00Z", Games: []string{"1.21.4", "1.21.5"}, Loaders: []string{"fabric"}, Needs: []map[string]any{}, Status: "listed"})
		mods = append(mods, map[string]any{"p": id, "v": "OldOld00", "n": "1", "t": id, "k": "mod", "c": "release", "w": "2024", "a": false, "d": []string{}, "x": []string{}})
	}
	requests := 0
	s := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++; m.ServeHTTP(w, r) }), "FABRIC", "1.21.4")
	notes, _ := json.Marshal(map[string]any{"mods": mods, "type": "FABRIC", "game": "1.21.4", "seen": "1.21.4"})
	s.req.Context.Notes = string(notes)
	if a := s.ask("version", "version", "1.21.5"); a.Change == nil || strings.Contains(a.Change.Env["MODRINTH_PROJECTS"], "Old") {
		t.Errorf("%+v", a.Failure)
	}
	if requests > 6 {
		t.Errorf("%d requests", requests)
	}
	contains(t, "full", s.ask("add", "project", mapper, "kind", "mod").Failure, "up to 150")
}

// Every sentence exists in English, and both languages fill in the same names.
func TestMinecraftTexts(t *testing.T) {
	text, err := os.ReadFile("../../../modules/minecraft-mods.star")
	if err != nil {
		t.Fatal(err)
	}
	english, rest, _ := strings.Cut(string(text), "\nDE = {")
	german, code, _ := strings.Cut(rest, "\n}\n")
	line, name := regexp.MustCompile(`(?m)^    "([a-z_]+)": "(.*)",$`), regexp.MustCompile(`\{[a-z]+\}`)
	names := func(s string) string {
		found := name.FindAllString(s, -1)
		slices.Sort(found)
		return strings.Join(found, " ")
	}
	known := map[string]string{}
	for _, m := range line.FindAllStringSubmatch(english, -1) {
		known[m[1]] = m[2]
		if !strings.Contains(code, `"`+m[1]+`"`) {
			t.Errorf("%s is not used", m[1])
		}
	}
	for _, m := range line.FindAllStringSubmatch(german, -1) {
		if known[m[1]] == "" || names(known[m[1]]) != names(m[2]) {
			t.Errorf("%s: %q and %q", m[1], known[m[1]], m[2])
		}
	}
	for _, m := range regexp.MustCompile(`say\(s, "([a-z_]+)"`).FindAllStringSubmatch(code, -1) {
		if known[m[1]] == "" {
			t.Errorf("%s has no text", m[1])
		}
	}
}
