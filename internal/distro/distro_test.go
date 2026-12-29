package distro

import "testing"

func TestParse(t *testing.T) {
	r := parse("PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nVERSION_ID=\"13\"\nVERSION_CODENAME=trixie\nID=debian\n")
	if r != (Release{"debian", "13", "trixie"}) || r.PHP() != "8.4" || r.Name() != "Debian" {
		t.Errorf("%+v", r)
	}
	if r = parse("ID=ubuntu\nVERSION_ID=\"24.04\"\n"); r.PHP() != "8.3" || r.Name() != "Ubuntu" {
		t.Errorf("%+v", r)
	}
	if r = parse("ID=ubuntu\nVERSION_ID=\"26.04\"\n"); r.PHP() != "8.5" {
		t.Errorf("%+v", r)
	}
}
