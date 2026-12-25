package server

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/siteops"
)

func TestSQLQuoting(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{mariadbIdent("a`; DROP"), "`a``; DROP`"},
		{mariadbString(`a'b\'`), `'a''b\\'''`},
		{mariadbIdent(mariadbPattern("shop_a%")), "`shop\\_a\\%`"},
		{pgIdent(`a"b`), `"a""b"`},
		{pgString(`a'b\`), `'a''b\'`},
	} {
		if c.got != c.want {
			t.Errorf("got %s, want %s", c.got, c.want)
		}
	}
}

func TestStripDefiners(t *testing.T) {
	long := "INSERT INTO t VALUES ('" + strings.Repeat("x", 200<<10) + " CREATE DEFINER=`a`@`b` ');\n"
	for in, want := range map[string]string{
		"/*!50017 DEFINER=`root`@`localhost`*/ /*!50003 TRIGGER x":                  "/*!50017 */ /*!50003 TRIGGER x",
		"/*!50003 CREATE*/ /*!50017 DEFINER=`root`@`%`*/ /*!50003 TRIGGER t BEFORE": "/*!50003 CREATE*/ /*!50017 */ /*!50003 TRIGGER t BEFORE",
		"/*!50013 DEFINER=`a b`@`%` SQL SECURITY DEFINER */\n":                      "/*!50013  SQL SECURITY DEFINER */\n",
		"CREATE DEFINER=`root`@`localhost` PROCEDURE `p`()\n":                       "CREATE  PROCEDURE `p`()\n",
		"create or replace algorithm=merge definer = 'x'@'%' view v":                "create or replace algorithm=merge  view v",
		"INSERT INTO t VALUES ('CREATE DEFINER=`a`@`b` x');\n":                      "INSERT INTO t VALUES ('CREATE DEFINER=`a`@`b` x');\n",
		"CREATE TABLE t (c text COMMENT 'DEFINER=`a`@`b`');":                        "CREATE TABLE t (c text COMMENT 'DEFINER=`a`@`b`');",
		long: long,
		"":   "",
	} {
		var out strings.Builder
		if err := stripDefiners(&out, strings.NewReader(in)); err != nil || out.String() != want {
			t.Errorf("%.80q became %.80q, want %.80q (%v)", in, out.String(), want, err)
		}
	}
}

func TestDecompress(t *testing.T) {
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	_, _ = z.Write([]byte("SELECT 1;"))
	_ = z.Close()
	for _, in := range [][]byte{packed.Bytes(), []byte("SELECT 1;")} {
		r, err := decompress(bytes.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(r); err != nil || string(got) != "SELECT 1;" {
			t.Errorf("%q %v", got, err)
		}
	}
	if r, err := decompress(strings.NewReader("")); err != nil {
		t.Error("an empty file is not an error here", r, err)
	}
}

func TestPipeReportsBothSides(t *testing.T) {
	broken := errors.New("source broke")
	full := errors.New("disk full")
	read := func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err }
	if err := pipe(func(w io.Writer) error { _, _ = w.Write([]byte("half")); return broken }, read); !errors.Is(err, broken) {
		t.Errorf("a broken source went unnoticed: %v", err)
	}
	write := func(w io.Writer) error { _, err := w.Write(make([]byte, 1<<20)); return err }
	if err := pipe(write, func(io.Reader) error { return full }); !errors.Is(err, full) {
		t.Errorf("a broken receiver went unnoticed: %v", err)
	}
	if err := pipe(write, read); err != nil {
		t.Error(err)
	}
}

func TestRestrictDump(t *testing.T) {
	const dump = "--\n-- PostgreSQL database dump\n--\n\n\\restrict aB3\n\nSET x = 1;\nCOPY t FROM stdin;\n\\restrict aB3\n\\.\n\\unrestrict aB3\n\n"
	const plain = "--\n-- PostgreSQL database dump\n--\n\n\n\nSET x = 1;\nCOPY t FROM stdin;\n\\restrict aB3\n\\.\n\n\n"
	long := strings.Repeat("x", 100<<10) + "\\restrict a\n"
	for in, want := range map[string]string{
		dump:                        plain,
		dump + dump:                 plain + plain,
		"\\! id\n":                  "\\! id\n",
		"\\unrestrict K\n\\! id":    "\\unrestrict K\n\\! id", // not our key: psql refuses it
		"\\restrict a b\n":          "\\restrict a b\n",
		"\\unrestrict \n":           "\\unrestrict \n",
		"SELECT 1;\n\\restrict a\n": "SELECT 1;\n\\restrict a\n",
		long:                        long,
		"":                          "",
	} {
		for _, key := range []string{"", "K2"} {
			prefix := ""
			if key != "" {
				prefix = "\\restrict K2\n"
			}
			var out strings.Builder
			if err := restrictDump(&out, strings.NewReader(in), key); err != nil || out.String() != prefix+want {
				t.Errorf("%.80q became %.160q, %v", in, out.String(), err)
			}
		}
	}
}

func TestImportSandboxIsThatOfTheSite(t *testing.T) {
	for _, engine := range []string{"mariadb", "postgresql"} {
		props := importSandbox("shop", engine)
		for _, p := range siteops.Sandbox("shop") {
			if !slices.Contains(props, p) && !strings.HasPrefix(p, "ReadWritePaths=") {
				t.Errorf("%s: %s is missing", engine, p)
			}
		}
		if slices.ContainsFunc(props, func(p string) bool { return strings.HasPrefix(p, "ReadWritePaths=") }) {
			t.Errorf("%s: a dump can write to the site, also when its code is locked", engine)
		}
	}
}
