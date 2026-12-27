package server

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
)

const mariadbSlowSample = `mariadbd, Version: 11.8.9-MariaDB (mariadb.org binary distribution). started with:
Tcp port: 0  Unix socket: /tmp/s
Time		    Id Command	Argument
# Time: 261227  3:32:12
# User@Host: user_a[user_a] @ localhost []
# Thread_id: 8  Schema: shop_a  QC_hit: No
# Query_time: 0.050208  Lock_time: 0.000000  Rows_sent: 1  Rows_examined: 0
# Rows_affected: 0  Bytes_sent: 134
use ` + "`shop_a`" + `;
SET timestamp=1798342332;
select * from t where name = 'bob';
# User@Host: user_a[user_a] @ localhost []
# Thread_id: 9  Schema: shop_a  QC_hit: No
# Query_time: 0.150194  Lock_time: 0.000000  Rows_sent: 1  Rows_examined: 0
SET timestamp=1798342332;
select *
  from t where name = 'eve
# not a header';
# User@Host: root[root] @ localhost []
# Thread_id: 11  Schema:   QC_hit: No
# Query_time: 9.050236  Lock_time: 0.000000  Rows_sent: 1  Rows_examined: 0
SET timestamp=1798342333;
select sleep(9);
# User@Host: user_b[user_b] @ localhost []
# Thread_id: 12  Schema: shop_b  QC_hit: No
# Query_time: 3.050236  Lock_time: 0.000000  Rows_sent: 1  Rows_examined: 0
SET timestamp=1798342333;
SELECT /*!40001 SQL_NO_CACHE */ * FROM t;
# User@Host: user_b[user_b] @ localhost []
# Thread_id: 12  Schema: shop_b  QC_hit: No
# Query_time: 3.050236  Lock_time: 0.000000  Rows_sent: 1  Rows_examined: 0
SET timestamp=1798342333;
# administrator command: Ping;
`

func TestSlowQueriesOfMariadb(t *testing.T) {
	table := &slowTable{}
	if err := table.readMariadb(strings.NewReader(mariadbSlowSample)); err != nil {
		t.Fatal(err)
	}
	want := []ops.SlowQuery{{Database: "shop_a", Query: "select * from t where name = ?", Count: 2, TotalMs: 200, MaxMs: 150}}
	if got := table.slowest(); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestSlowQueriesOfPostgres(t *testing.T) {
	rows, err := countedQueries(`{"id" : "1 5 7", "database" : "shop_a", "query" : "select *\n from t where name = $1", "count" : 3, "total" : 300, "max" : 200}
{"id" : "1 5 8", "database" : "shop_a", "query" : "select * from t where name = 'bob'", "count" : 1, "total" : 150, "max" : 150}
{"id" : "2 5 7", "database" : "", "query" : "select 'cut", "count" : 1, "total" : 100, "max" : 100}
`)
	if err != nil {
		t.Fatal(err)
	}
	rec := slowRecording{Version: "17", Cluster: "nosuch"}
	if !rec.keep(rows) || rec.keep(rows) {
		t.Error("changed is wrong")
	}
	rec.keep([]countedQuery{{ID: "1 5 7", Count: 1, Total: 250, Max: 250}}) // forgotten and seen again; the others are gone
	table := &slowTable{}
	for _, q := range rec.Kept {
		table.add(slowKey{q.Database, q.Query}, q.OldCount+q.Count, q.OldTotal+q.Total, q.Max)
	}
	want := []ops.SlowQuery{{Database: "shop_a", Query: "select * from t where name = ?", Count: 5, TotalMs: 700, MaxMs: 250}, {Query: "select ?", Count: 1, TotalMs: 100, MaxMs: 100}}
	if got := table.slowest(); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	for i := range 2 * slowKept {
		rec.keep([]countedQuery{{ID: word(i), Query: "x", Count: 1, Total: 1, Max: 1}})
	}
	if len(rec.Kept) != slowKept || rec.Kept[0].OldTotal != 300 {
		t.Errorf("%d kept, first %+v", len(rec.Kept), rec.Kept[0])
	}
	if _, err := countedQueries("ERROR"); err == nil {
		t.Error("no error")
	}
}

func TestSQLWithoutValues(t *testing.T) {
	for _, test := range []struct {
		postgres  bool
		sql, want string
	}{
		{false, `SELECT a1, "s" FROM t WHERE b='it''s' AND c = 'a\'s' AND d IN (1, 2.5e-3 ,0xFF) -- s`, "SELECT a1, ? FROM t WHERE b=? AND c = ? AND d IN (?, …)"},
		{false, "INSERT INTO `t1` VALUES (1,'s'),(2,'s') , (3,NULL) # s", "INSERT INTO `t1` VALUES (?, …), …"},
		{false, "SELECT 1 /* s */ , .5, 'cut s", "SELECT ? , ?, ?"},
		{true, `SELECT "name" FROM t WHERE a = 'c:\' AND b = E'\'s' AND c = $1 AND d = $x$ s 's $x$ AND e = $$s$$`, `SELECT "name" FROM t WHERE a = ? AND b = E? AND c = ? AND d = ? AND e = ?`},
		{true, "SELECT $x$ s", "SELECT ?"},
		{true, "/* s", ""},
		{true, `SELECT a WHERE b LIKE'%\' AND c = 'secret'`, "SELECT a WHERE b LIKE? AND c = ?"},
		{true, `SELECT E'\' s'`, "SELECT E?"},
		{true, "SELECT /* a /* b */ s */ 1", "SELECT ?"},
		{false, "SELECT /* a /* b */ c", "SELECT c"},
		{true, "SELECT $größe$ s 's $größe$, $12", "SELECT ?, ?"},
		{true, "SELECT 1 --s's\n, 's'", "SELECT ? , ?"},
		{false, "SELECT 1--'a\ns'", "SELECT ?--?"},
		{false, "\\", "\\"},
	} {
		if got := plainSQL(test.sql, test.postgres); got != test.want {
			t.Errorf("%s:\n got %s\nwant %s", test.sql, got, test.want)
		}
	}
	if got := plainSQL("SELECT a FROM t WHERE x = '"+strings.Repeat("s", 1<<20), false); got != "SELECT a FROM t WHERE x = ?" {
		t.Errorf("%.80s", got)
	}
}

func TestSlowTableHasALimit(t *testing.T) {
	table := &slowTable{}
	for i := range 3 * slowQueriesKnown {
		table.add(slowKey{"shop", "SELECT " + word(i)}, 1, 10, 10)
		table.add(slowKey{"shop", "SELECT slow"}, 1, 1000, 1000)
	}
	got := table.slowest()
	if len(table.entries) > slowQueriesKnown || len(got) != slowQueriesShown || got[0].Count != 3*slowQueriesKnown {
		t.Errorf("%d kept, %d shown, first %+v", len(table.entries), len(got), got[0])
	}
}

func TestSlowRecordingEnds(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Unix()
	rec := slowRecording{Started: now - 10, Until: now + 100, Dir: dir, File: "slow.log"}
	if slowIsOver(rec) {
		t.Error("over without a file")
	}
	put(t, dir+"/slow.log", []byte("small"), time.Now())
	if slowIsOver(rec) {
		t.Error("over too early")
	}
	for name, change := range map[string]func(r *slowRecording){
		"time": func(r *slowRecording) { r.Until = now }, "clock set back": func(r *slowRecording) { r.Started = now + 1000 },
		"size": func(*slowRecording) {
			if err := os.Truncate(dir+"/slow.log", slowBytes+1); err != nil {
				t.Fatal(err)
			}
		},
	} {
		next := rec
		if change(&next); !slowIsOver(next) {
			t.Errorf("%s: goes on", name)
		}
	}
}

func TestSlowLogIsNoLink(t *testing.T) {
	dir := t.TempDir()
	put(t, dir+"/other", []byte(mariadbSlowSample), time.Now())
	if err := os.Symlink("other", dir+"/slow.log"); err != nil {
		t.Fatal(err)
	}
	if err := (mariadbSlow{}).read(t.Context(), slowRecording{Dir: dir, File: "slow.log"}, &slowTable{}); err == nil {
		t.Error("it was read")
	}
	if err := (mariadbSlow{}).read(t.Context(), slowRecording{Dir: dir + "/gone", File: "slow.log"}, &slowTable{}); err != nil {
		t.Errorf("a server that is gone: %v", err)
	}
}

func TestPostgresLibraries(t *testing.T) {
	const file = "/etc/postgresql/17/main/conf.d/" + postgresSlowFile
	for _, test := range []struct {
		set  postgresFiles
		want string // "" for a refusal
	}{
		{postgresFiles{}, "pg_stat_statements"},
		{postgresFiles{Libraries: `auto_explain, "$libdir/x-y"`}, `auto_explain, "$libdir/x-y",pg_stat_statements`},
		{postgresFiles{Libraries: "auto_explain", Altered: 1}, ""},
		{postgresFiles{Mistakes: 1}, ""},
		{postgresFiles{Libraries: "pg_stat_statements"}, ""},
		{postgresFiles{Libraries: "a'\nlog_statement = 'all"}, ""},
		{postgresFiles{Libraries: `a\b`}, ""},
	} {
		got, err := withSlowLibrary(test.set)
		if got != test.want || (err == nil) != (test.want != "") {
			t.Errorf("%+v: %q %v", test, got, err)
		}
	}
	if err := (postgresFiles{Decides: file}).lets(file); err != nil {
		t.Error(err)
	}
	for _, set := range []postgresFiles{{Decides: file, Mistakes: 1}, {Decides: "/etc/postgresql/17/main/conf.d/99-x.conf"}, {}} {
		if set.lets(file) == nil {
			t.Errorf("%+v is accepted", set)
		}
	}
}

func TestPostgresSlowFile(t *testing.T) {
	path := t.TempDir()
	dir, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for _, value := range []string{"top", "none"} {
		if err := writeSlowFile(dir, slowSettings(value)); err != nil {
			t.Fatal(err)
		}
		text, err := os.ReadFile(path + "/" + postgresSlowFile)
		if err != nil || !strings.HasSuffix(string(text), "\npg_stat_statements.track = "+value+"\n") || strings.Contains(string(text), "shared_preload") {
			t.Errorf("%s: %s %v", value, text, err)
		}
	}
	if left, _ := os.ReadDir(path); len(left) != 1 {
		t.Error(left)
	}
	for _, args := range [][]string{
		{}, {"17", "main"}, {"../17", "main", "remove"}, {"17", "main/..", "remove"}, {"17", "main", "track", "all"}, {"17", "main", "load", "a'"}, {"17", "main", "load"},
	} {
		if err := postgresSlowHelper(args); err == nil {
			t.Errorf("%q is accepted", args)
		}
	}
}
