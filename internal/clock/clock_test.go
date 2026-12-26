package clock

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestZoneFollowsTheServer(t *testing.T) {
	before := file
	t.Cleanup(func() { file = before; last.Store(nil) })
	file = filepath.Join(t.TempDir(), "localtime")
	point := func(target string) {
		t.Helper()
		_ = os.Remove(file)
		if err := os.Symlink(target, file); err != nil {
			t.Fatal(err)
		}
	}
	if Zone() != time.Local {
		t.Error("without a file it isn't the zone of the start")
	}
	for target, hour := range map[string]int{"/usr/share/zoneinfo/Asia/Tokyo": 9, "../usr/share/zoneinfo/Etc/UTC": 0} {
		point(target)
		if got := At(0).Hour(); got != hour {
			t.Errorf("%s: %d o'clock", target, got)
		}
	}
	for _, target := range []string{"/usr/share/zoneinfo/No/Such", "/usr/share/zoneinfo/../../../etc/shadow", "/somewhere"} {
		if point(target); Zone() != time.Local {
			t.Errorf("%s is taken as a zone", target)
		}
	}
}
