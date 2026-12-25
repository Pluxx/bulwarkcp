package server

import "testing"

func TestCheckWritable(t *testing.T) {
	const table = `100 90 0:40 / /srv/sites ro,nosuid,nodev - tmpfs tmpfs rw
101 100 8:1 /srv/sites/a /srv/sites/a ro,relatime master:1 - ext4 /dev/sda1 rw
102 101 8:1 /srv/sites/a/tmp /srv/sites/a/tmp rw,relatime - ext4 /dev/sda1 rw
103 101 8:1 /srv/sites/a/app/up /srv/sites/a/app/up\040loads rw,relatime - ext4 /dev/sda1 rw
`
	const app = "/srv/sites/a/app"
	for name, c := range map[string]struct {
		more    string
		folders []string
		ok      bool
	}{
		"all in place":              {"", []string{"/srv/sites/a/tmp", app + "/up loads"}, true},
		"a link to the whole app":   {"104 101 8:1 / " + app + " rw - ext4 x rw\n", []string{app + "/up loads", app + "/cache"}, false},
		"missing":                   {"", []string{app + "/cache"}, false},
		"read-only":                 {"104 101 8:1 / " + app + "/cache ro - ext4 x rw\n", []string{app + "/cache"}, false},
		"covered by a second mount": {"104 103 8:1 / " + app + "/up\\040loads ro - ext4 x rw\n", []string{app + "/up loads"}, false},
	} {
		if err := checkWritable(table+c.more, c.folders); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, args := range [][]string{{}, {"--"}, {"/a", "--"}, {"--", "/bin/true"}, {"/a"}} {
		if err := mountGuard(args); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}
