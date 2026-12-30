package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path"
	"strings"
	"testing"
)

type zipEntry struct {
	name, text string
	mode       os.FileMode
}

func zipOf(t *testing.T, entries ...zipEntry) string {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		header.SetMode(e.mode | 0o644)
		f, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e.text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func stage(t *testing.T, home *os.Root, plan savegame, upload string) error {
	t.Helper()
	plan.Volume, plan.Size = "g_data", int64(len(upload))
	if plan.Room == 0 {
		plan.Room = 1 << 20
	}
	header, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	return stageSave(home, strings.NewReader(string(header)+"\n"+upload))
}

func worldFiles(t *testing.T, home *os.Root) map[string]string {
	t.Helper()
	files := map[string]string{}
	for name, text := range filesIn(t, home) {
		if inside, ok := strings.CutPrefix(name, volumePath("g_data")+"/"); ok {
			files[inside] = text
		}
	}
	return files
}

func gameHome(t *testing.T, files map[string]string) *os.Root {
	t.Helper()
	all := map[string]string{volumePath("g_data") + "/keep": "k"}
	for name, text := range files {
		all[volumePath("g_data")+"/"+name] = text
	}
	return stackHome(t, all)
}

func TestSavegameAndBack(t *testing.T) {
	save := zipOf(t, zipEntry{name: "level.dat0", text: "map"})
	paper := zipOf(t,
		zipEntry{name: "srv/world/level.dat", text: "new"}, zipEntry{name: "srv/world/region/r", text: "new"},
		zipEntry{name: "srv/world_nether/level.dat", text: "new"}, zipEntry{name: "srv/other", text: "not part of it"},
	)
	minecraft := savegame{Path: "world", Marker: "level.dat", Siblings: []string{"_nether", "_the_end"}}
	for name, c := range map[string]struct {
		plan           savegame
		upload         string
		before, during map[string]string
	}{
		"one file":       {savegame{Path: "saves/world.zip"}, save, map[string]string{"saves/world.zip": "old", "saves/auto.zip": "a"}, map[string]string{"saves/world.zip": save, "saves/auto.zip": "a"}},
		"nothing before": {savegame{Path: "saves/world.zip"}, save, nil, map[string]string{"saves/world.zip": save}},
		"a folder and its siblings": {minecraft, paper, map[string]string{"world/level.dat": "old", "world/gone": "old", "world_the_end/x": "old"},
			map[string]string{"world/level.dat": "new", "world/region/r": "new", "world_nether/level.dat": "new"}},
		"the ZIP is the world": {minecraft, zipOf(t, zipEntry{name: "level.dat", text: "new"}, zipEntry{name: "DIM-1/r", text: "new"}), map[string]string{"world/level.dat": "old", "world_nether/x": "old"},
			map[string]string{"world/level.dat": "new", "world/DIM-1/r": "new"}},
		"a folder that the game named": {savegame{Path: "0/*", Marker: "Level.sav"}, zipOf(t, zipEntry{name: `AB\Level.sav`, text: "new"}, zipEntry{name: `AB\backup\1\Level.sav`, text: "b"}), map[string]string{"0/F00/Level.sav": "old"},
			map[string]string{"0/F00/Level.sav": "new", "0/F00/backup/1/Level.sav": "b"}},
	} {
		t.Run(name, func(t *testing.T) {
			home := gameHome(t, c.before)
			start := worldFiles(t, home)
			if err := errors.Join(stage(t, home, c.plan, c.upload), undoSave(home)); err != nil {
				t.Fatal(err)
			}
			if got := worldFiles(t, home); !equalFiles(got, start) {
				t.Fatalf("staging or an early undo changed the live files: %v", got)
			}
			if err := swapSave(home); err != nil {
				t.Fatal(err)
			}
			c.during["keep"] = "k"
			if got := worldFiles(t, home); !equalFiles(got, c.during) {
				t.Errorf("with the savegame: %v", got)
			}
			if err := errors.Join(undoSave(home), undoSave(home)); err != nil {
				t.Fatal(err)
			}
			if got := worldFiles(t, home); !equalFiles(got, start) {
				t.Errorf("after going back: %v", got)
			}
		})
	}
}

func TestSavegameRefused(t *testing.T) {
	world := savegame{Path: "world", Marker: "level.dat"}
	level := zipEntry{name: "w/level.dat", text: "new"}
	damaged := []byte(zipOf(t, zipEntry{name: "level.dat", text: strings.Repeat("abc", 99)}))
	damaged[45] ^= 0xff
	for name, c := range map[string]struct {
		plan   savegame
		upload string
	}{
		"not a ZIP":       {savegame{Path: "saves/world.zip"}, "text"},
		"no world":        {world, zipOf(t, zipEntry{name: "readme", text: "x"})},
		"two worlds":      {world, zipOf(t, level, zipEntry{name: "v/level.dat", text: "x"})},
		"out of the ZIP":  {world, zipOf(t, level, zipEntry{name: "w/../../../evil", text: "x"})},
		"absolute":        {world, zipOf(t, zipEntry{name: "level.dat", text: "x"}, zipEntry{name: "/etc/evil", text: "x"})},
		"a link":          {world, zipOf(t, level, zipEntry{name: "w/link", text: "/etc/passwd", mode: os.ModeSymlink})},
		"the same twice":  {world, zipOf(t, level, level)},
		"two with number": {savegame{Path: "w/Home", Marker: "_main.*.ok"}, zipOf(t, zipEntry{name: "a/_main.1.ok", text: "x"}, zipEntry{name: "b/_main.2.ok", text: "x"})},
		"no room":         {savegame{Path: "world", Marker: "level.dat", Room: 2}, zipOf(t, level)},
		"damaged":         {world, string(damaged)},
		"no world so far": {savegame{Path: "none/*", Marker: "level.dat"}, zipOf(t, level)},
	} {
		home := gameHome(t, map[string]string{"world/level.dat": "old"})
		err := stage(t, home, c.plan, c.upload)
		if _, ok := errors.AsType[saveRefused](err); !ok {
			t.Errorf("%s: %v", name, err)
		}
		if got := worldFiles(t, home); !equalFiles(got, map[string]string{"keep": "k", "world/level.dat": "old"}) {
			t.Errorf("%s: the live files changed: %v", name, got)
		}
	}
	home := stackHome(t, map[string]string{"compose.yaml": ""})
	if _, ok := errors.AsType[saveRefused](stage(t, home, world, zipOf(t, level))); !ok {
		t.Error("no message without the volume")
	}
}

// A container can put links into its volume.
func TestSavegamesAndConfigsFollowNoLinks(t *testing.T) {
	for _, target := range []string{t.TempDir(), "../../../../.."} { // out of the stack and to its own Compose file
		home := gameHome(t, map[string]string{"compose.yaml": "x"})
		at := volumePath("g_data")
		if err := home.Symlink(target, at+"/saves"); err != nil {
			t.Fatal(err)
		}
		if err := stage(t, home, savegame{Path: "saves/world.wld"}, "x"); err == nil {
			t.Error("the savegame followed a link to", target)
		}
		if answer, err := readConfig(home, configCall{Volume: "g_data", Path: "saves/compose.yaml"}); err == nil {
			t.Errorf("the settings file followed a link: %+v", answer)
		}
		// The link comes after the check.
		if err := errors.Join(home.Remove(at+"/saves"), stage(t, home, savegame{Path: "saves/world.wld"}, "x"), home.Remove(at+"/saves"), home.Symlink(target, at+"/saves")); err != nil {
			t.Fatal(err)
		}
		if err := swapSave(home); err == nil {
			t.Error("the swap followed a link to", target)
		}
	}
}

func TestStackConfig(t *testing.T) {
	home := gameHome(t, map[string]string{"a.json": "one", "binary": "a\x00b", "large": strings.Repeat("x", maxStackConfig+1)})
	at := volumePath("g_data")
	if err := errors.Join(home.Chmod(at+"/a.json", 0o640), home.Symlink("a.json", at+"/link")); err != nil {
		t.Fatal(err)
	}
	read := func(name string) configAnswer {
		answer, err := readConfig(home, configCall{Volume: "g_data", Path: name})
		if err != nil {
			t.Fatal(err)
		}
		return answer
	}
	if !read("none/x").Missing || !read("binary").Odd || !read("large").Large || !read("link").Odd {
		t.Error("a file that can't be edited was opened")
	}
	first := read("a.json")
	call := configCall{Volume: "g_data", Path: "a.json", Text: []byte("two")}
	if answer, err := writeConfig(home, call, first.Etag); err != nil || !answer.Changed || string(read("a.json").Text) != "one" {
		t.Errorf("a stale version was saved: %+v, %v", answer, err)
	}
	call.Etag = first.Etag
	answer, err := writeConfig(home, call, first.Etag)
	if now := read("a.json"); err != nil || string(now.Text) != "two" || now.Etag != answer.Etag {
		t.Errorf("%+v, %+v, %v", now, answer, err)
	}
	st, err := home.Stat(at + "/a.json")
	if err != nil || st.Mode().Perm() != 0o640 {
		t.Error("the mode changed:", st.Mode(), err)
	}
	for name := range worldFiles(t, home) {
		if strings.HasPrefix(path.Base(name), ".bulwarkcp") {
			t.Error("left behind:", name)
		}
	}
}

func TestOldWorldSurvivesAnotherUpload(t *testing.T) {
	home := gameHome(t, map[string]string{"w.wld": "old"})
	plan := savegame{Path: "w.wld"}
	if err := errors.Join(stage(t, home, plan, "one"), swapSave(home), stage(t, home, plan, "two"), swapSave(home), undoSave(home)); err != nil {
		t.Fatal(err)
	}
	if got := worldFiles(t, home)["w.wld"]; got != "one" {
		t.Errorf("after going back: %q", got)
	}
	kept := false
	for name, text := range filesIn(t, home) {
		kept = kept || strings.HasPrefix(name, saveKept) && text == "old"
	}
	if !kept {
		t.Error("the first world is gone")
	}
}

func TestUndoAgainAfterItFailedHalfway(t *testing.T) {
	home := gameHome(t, map[string]string{"world/level.dat": "old", "world_nether/x": "old"})
	start := worldFiles(t, home)
	upload := zipOf(t, zipEntry{name: "w/level.dat", text: "new"}, zipEntry{name: "w_nether/level.dat", text: "new"})
	if err := errors.Join(stage(t, home, savegame{Path: "world", Marker: "level.dat", Siblings: []string{"_nether"}}, upload), swapSave(home)); err != nil {
		t.Fatal(err)
	}
	plan, err := readSavegame(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(undoMove(home, plan.Moves[0]), undoSave(home)); err != nil {
		t.Fatal(err)
	}
	if got := worldFiles(t, home); !equalFiles(got, start) {
		t.Errorf("after the second undo: %v", got)
	}
}

// A container can make a file that looks huge and takes no room.
func TestSavegameDownloadHasALimit(t *testing.T) {
	home := gameHome(t, map[string]string{"world/level.dat": "l"})
	f, err := home.Create(volumePath("g_data") + "/world/huge")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(maxWorld); err != nil {
		t.Fatal(err)
	}
	err = findSave(home, strings.NewReader(`{"Volume":"g_data","Path":"world","Marker":"level.dat"}`))
	if _, ok := errors.AsType[saveRefused](err); !ok {
		t.Errorf("%v", err)
	}
}

// What a person downloads must be what they can upload again.
func TestSavegameDownload(t *testing.T) {
	valheim := savegame{Path: "worlds_local/Home", Marker: "_main.*.ok"}
	for name, c := range map[string]struct {
		plan  savegame
		files map[string]string
		world []string // what has to come back
	}{
		"one file": {savegame{Path: "saves/world.wld"}, map[string]string{"saves/world.wld": "map", "saves/auto.wld": "a"}, []string{"saves/world.wld"}},
		"a folder and its siblings": {savegame{Path: "world", Marker: "level.dat", Siblings: []string{"_nether", "_the_end"}},
			map[string]string{"world/level.dat": "l", "world/region/r": "r", "world_nether/level.dat": "n", "secret": "s"}, []string{"world/level.dat", "world/region/r", "world_nether/level.dat"}},
		"a folder that the game named": {savegame{Path: "0/*", Marker: "Level.sav"}, map[string]string{"0/F00/Level.sav": "l"}, []string{"0/F00/Level.sav"}},
		"a marker with a number":       {valheim, map[string]string{"worlds_local/Home/_main.4.ok": "4", "worlds_local/Home/_main.5.ok": "5", "worlds_local/Home/c/1": "c", "worlds_local/Farm/_main.1.ok": ".old"}, []string{"worlds_local/Home/_main.5.ok", "worlds_local/Home/c/1"}},
	} {
		home := gameHome(t, c.files)
		c.plan.Volume = "g_data"
		call, err := json.Marshal(c.plan)
		if err != nil {
			t.Fatal(err)
		}
		var packed bytes.Buffer
		if err := errors.Join(findSave(home, bytes.NewReader(call)), packSave(home, bytes.NewReader(call), &packed)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(packed.String(), "secret") || strings.Contains(packed.String(), ".old") {
			t.Errorf("%s: other files are in the download", name)
		}
		for _, file := range c.world {
			if err := home.WriteFile(volumePath("g_data")+"/"+file, []byte("later"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := errors.Join(stage(t, home, c.plan, packed.String()), swapSave(home)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := worldFiles(t, home)
		for _, file := range c.world {
			if got[file] != c.files[file] {
				t.Errorf("%s: %s is %q", name, file, got[file])
			}
		}
	}
}

func TestSavegameDownloadRefused(t *testing.T) {
	outside := volumePath("g_data")
	for name, c := range map[string]struct {
		plan  savegame
		files map[string]string
		links map[string]string
	}{
		"no world":             {savegame{Path: "world", Marker: "level.dat"}, map[string]string{"x": "x"}, nil},
		"no marker":            {savegame{Path: "w/Home", Marker: "_main.*.ok"}, map[string]string{"w/Home/_main.1.tmp": "d"}, nil},
		"the file is a link":   {savegame{Path: "world.wld"}, nil, map[string]string{"world.wld": "../../compose.yaml"}},
		"the folder is a link": {savegame{Path: "saves/world.wld"}, map[string]string{"real/world.wld": "x"}, map[string]string{"saves": "real"}},
		"the marker is a link": {savegame{Path: "world", Marker: "level.dat"}, map[string]string{"world/x": "x"}, map[string]string{"world/level.dat": "x"}},
	} {
		home := gameHome(t, c.files)
		for at, to := range c.links {
			if err := home.Symlink(to, outside+"/"+at); err != nil {
				t.Fatal(err)
			}
		}
		c.plan.Volume = "g_data"
		call, _ := json.Marshal(c.plan)
		var packed bytes.Buffer
		if err := packSave(home, bytes.NewReader(call), &packed); err == nil || packed.Len() != 0 {
			t.Errorf("%s: %v, %d bytes", name, err, packed.Len())
		}
	}
}
