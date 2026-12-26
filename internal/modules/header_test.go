package modules

import (
	"slices"
	"strings"
	"testing"
)

const goodHeader = `# bulwarkcp-module: 1
# name: minecraft-mods
# title: Mods: all of them
# summary: Größe zählt
# version: 1.0.0
# author: BulwarkCP
# recipes: minecraft-java, other
# hosts: api.modrinth.com, modrinth.com

# a comment that is no header: x
def page(ctx): pass
`

func TestParseHeader(t *testing.T) {
	h, err := ParseHeader(goodHeader)
	if err != nil {
		t.Fatal(err)
	}
	if h.Name != "minecraft-mods" || h.Title != "Mods: all of them" || h.Summary != "Größe zählt" ||
		!slices.Equal(h.Recipes, []string{"minecraft-java", "other"}) || !slices.Equal(h.Hosts, []string{"api.modrinth.com", "modrinth.com"}) {
		t.Errorf("%+v", h)
	}
	none, err := ParseHeader(strings.Replace(goodHeader, "# hosts: api.modrinth.com, modrinth.com", "# hosts:", 1))
	if err != nil || none.Hosts == nil || len(none.Hosts) != 0 || none.Background {
		t.Errorf("without hosts: %+v, %v", none, err)
	}
	for value, want := range map[string]bool{"yes": true, "no": false} {
		if h, err := ParseHeader(strings.Replace(goodHeader, "# author", "# background: "+value+"\n# author", 1)); err != nil || h.Background != want {
			t.Errorf("background: %s: %v, %v", value, h.Background, err)
		}
	}
}

func TestParseHeaderRefuses(t *testing.T) {
	const hosts = "api.modrinth.com, modrinth.com"
	for name, c := range map[string][2]string{
		"no module":                     {"# bulwarkcp-module: 1\n", ""},
		"empty line first":              {"# bulwarkcp-module", "\n# bulwarkcp-module"},
		"other version":                 {"module: 1", "module: 2"},
		"unknown key":                   {"# version", "# homepage: x\n# version"},
		"background is no yes or no":    {"# version", "# background: true\n# version"},
		"key twice":                     {"# version", "# name: other\n# version"},
		"no space":                      {"# version", "#version"},
		"plain comment":                 {"# version", "# hello\n# version"},
		"missing key":                   {"# author: BulwarkCP\n", ""},
		"cut in two":                    {"# author", "\n# author"},
		"empty value":                   {"BulwarkCP", " "},
		"upper-case name":               {"name: minecraft-mods", "name: Minecraft"},
		"name with a path":              {"name: minecraft-mods", "name: ../mods"},
		"short name":                    {"name: minecraft-mods", "name: m"},
		"long title":                    {"Mods: all of them", strings.Repeat("x", 61)},
		"tab in the title":              {"Mods: all of them", "Mods\tx"},
		"line that only looks like one": {"# hosts", "# hosts\u2028"},
		"bidi in the title":             {"Mods: all of them", "Mods \u202eexe"},
		"invisible character":           {"Mods: all of them", "Mo\u200bds"},
		"bidi in the code":              {"pass", "pass # \u2066"},
		"carriage return":               {"pass", "pass\r"},
		"NUL":                           {"pass", "pass\x00"},
		"no UTF-8":                      {"pass", "\xff"},
		"strange version":               {"version: 1.0.0", "version: latest"},
		"no recipe":                     {"recipes: minecraft-java, other", "recipes: ,"},
		"recipe twice":                  {"recipes: minecraft-java, other", "recipes: other, other"},
		"six hosts":                     {hosts, "a.example.com,b.example.com,c.example.com,d.example.com,e.example.com,f.example.com"},
		"host twice":                    {hosts, "modrinth.com, modrinth.com"},
		"localhost":                     {hosts, "localhost"},
		"name below localhost":          {hosts, "a.localhost"},
		"local network":                 {hosts, "router.local"},
		"no dot":                        {hosts, "modrinth"},
		"IPv4":                          {hosts, "10.0.0.1"},
		"short IPv4":                    {hosts, "127.1"},
		"hexadecimal IPv4":              {hosts, "0x7f.0x1"},
		"IPv6":                          {hosts, "[::1]"},
		"port":                          {hosts, "modrinth.com:8443"},
		"wildcard":                      {hosts, "*.modrinth.com"},
		"upper-case host":               {hosts, "Modrinth.com"},
		"address":                       {hosts, "https://modrinth.com"},
		"dot at the end":                {hosts, "modrinth.com."},
		"empty label":                   {hosts, "a..com"},
		"hyphen at the start":           {hosts, "-a.com"},
		"homograph":                     {hosts, "mоdrinth.com"}, // a Cyrillic letter
		"user":                          {hosts, "x@modrinth.com"},
		"too large":                     {"pass", strings.Repeat("x", MaxScript)},
	} {
		changed := strings.Replace(goodHeader, c[0], c[1], 1)
		if changed == goodHeader {
			t.Fatalf("%s: nothing replaced", name)
		}
		if h, err := ParseHeader(changed); err == nil {
			t.Errorf("%s: accepted: %+v", name, h)
		}
	}
	if _, err := ParseHeader(""); err == nil {
		t.Error("an empty file: accepted")
	}
}
