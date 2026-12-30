package server

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
)

// SQL reaches the clients through stdin, never through arguments. Every value in it goes through one of these helpers,
// although the validators already limit names and passwords to characters that need no quoting.

func mariadbIdent(s string) string { return "`" + strings.ReplaceAll(s, "`", "``") + "`" }

func mariadbString(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(s) + "'"
}

// mariadbPattern is a name as GRANT stores it: there "_" and "%" are wildcards, and a_b would also open axb.
func mariadbPattern(s string) string { return strings.NewReplacer(`_`, `\_`, `%`, `\%`).Replace(s) }

func pgIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func pgString(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

type mariadb struct{}

func (mariadb) system() []string {
	return []string{"mysql", "information_schema", "performance_schema", "sys"}
}

func (mariadb) query(ctx context.Context, format string, args ...any) (string, error) {
	return sqlClient(ctx, exec.Cmd{
		Bin: exec.Mariadb, Args: []string{"--no-defaults", "--user=root", "--batch", "--skip-column-names", "--raw"},
	}, fmt.Sprintf(format, args...))
}

func sqlClient(ctx context.Context, c exec.Cmd, sql string) (string, error) {
	var stdout strings.Builder
	c.Stdin, c.Stdout = strings.NewReader(sql), &stdout
	_, err := exec.Run(ctx, c)
	return strings.TrimSpace(stdout.String()), databaseError(err)
}

func sqlCount(text string, err error) (int, error) {
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(text)
}

func parseSizes(text string, err error) ([]ops.DBInfo, error) {
	list := []ops.DBInfo{}
	if err != nil {
		return list, err
	}
	for line := range strings.Lines(text) {
		name, size, _ := strings.Cut(strings.TrimSpace(line), "\t")
		bytes, err := strconv.ParseInt(size, 10, 64)
		if err != nil {
			return list, fmt.Errorf("size of database %s: %w", name, err)
		}
		list = append(list, ops.DBInfo{Name: name, Size: bytes})
	}
	return list, nil
}

func (m mariadb) list(ctx context.Context) ([]ops.DBInfo, error) {
	return parseSizes(m.query(ctx, `SELECT s.SCHEMA_NAME, CAST(COALESCE(SUM(t.DATA_LENGTH + t.INDEX_LENGTH), 0) AS UNSIGNED)
FROM information_schema.SCHEMATA s LEFT JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = s.SCHEMA_NAME
GROUP BY s.SCHEMA_NAME ORDER BY s.SCHEMA_NAME;`))
}

func (m mariadb) hasDatabase(ctx context.Context, name string) (bool, error) {
	n, err := sqlCount(m.query(ctx, "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = %s;", mariadbString(name)))
	return n > 0, err
}

func (m mariadb) userState(ctx context.Context, user string) (exists, managed bool, err error) {
	n, err := sqlCount(m.query(ctx, "SELECT COUNT(*) FROM mysql.user WHERE User = %s;", mariadbString(user)))
	if err != nil || n == 0 {
		return false, false, err
	}
	n, err = sqlCount(m.query(ctx, "SELECT COUNT(*) FROM information_schema.USER_PRIVILEGES WHERE GRANTEE LIKE %s AND PRIVILEGE_TYPE <> 'USAGE';",
		mariadbString("'"+mariadbPattern(user)+"'@%")))
	if err != nil || n > 0 {
		return true, false, err
	}
	// Rights can also come from a role, from the database of the server itself, or be handed on to others.
	n, err = sqlCount(m.query(ctx, `SELECT (SELECT COUNT(*) FROM mysql.roles_mapping WHERE User = %[1]s)
+ (SELECT COUNT(*) FROM mysql.db WHERE User = %[1]s AND (Grant_priv = 'Y' OR 'mysql' LIKE Db OR 'sys' LIKE Db))
+ (SELECT COUNT(*) FROM mysql.tables_priv WHERE User = %[1]s AND Db IN ('mysql', 'sys'))
+ (SELECT COUNT(*) FROM mysql.columns_priv WHERE User = %[1]s AND Db IN ('mysql', 'sys'))
+ (SELECT COUNT(*) FROM mysql.procs_priv WHERE User = %[1]s AND Db IN ('mysql', 'sys'))
+ (SELECT COUNT(*) FROM mysql.proxies_priv WHERE User = %[1]s);`, mariadbString(user)))
	return true, n == 0, err
}

func (m mariadb) strangers(ctx context.Context, name, user string) (int, error) {
	db, u := mariadbString(mariadbPattern(name)), mariadbString(user)
	// Db in mysql.db is a pattern, which can fit several databases. Accounts without a name are from the test database.
	return sqlCount(m.query(ctx, `SELECT (SELECT COUNT(*) FROM mysql.db WHERE (Db = %[1]s OR User <> '' AND %[3]s LIKE Db) <> (User = %[2]s))
+ (SELECT COUNT(*) FROM mysql.tables_priv WHERE (Db = %[3]s) <> (User = %[2]s));`, db, u, mariadbString(name)))
}

// Sign-in works over the socket and over TCP, which the server sees as two different hosts.
func mariadbAccounts(user string) [2]string {
	return [2]string{mariadbString(user) + "@'localhost'", mariadbString(user) + "@'127.0.0.1'"}
}

func (m mariadb) create(ctx context.Context, name, user, password string) error {
	sql := "CREATE DATABASE " + mariadbIdent(name) + " CHARACTER SET utf8mb4;\n"
	for _, account := range mariadbAccounts(user) {
		sql += fmt.Sprintf("CREATE USER %s IDENTIFIED BY %s;\nGRANT ALL PRIVILEGES ON %s.* TO %[1]s;\n",
			account, mariadbString(password), mariadbIdent(mariadbPattern(name)))
	}
	_, err := m.query(ctx, "%s", sql)
	return err
}

func (m mariadb) password(ctx context.Context, user, password string) error {
	sql := ""
	for _, account := range mariadbAccounts(user) {
		sql += fmt.Sprintf("ALTER USER IF EXISTS %s IDENTIFIED BY %s;\n", account, mariadbString(password))
	}
	_, err := m.query(ctx, "%s", sql)
	return err
}

func (m mariadb) drop(ctx context.Context, name, user string) error {
	accounts := mariadbAccounts(user)
	_, err := m.query(ctx, "DROP USER IF EXISTS %s, %s;\nKILL USER %s;\nDROP DATABASE IF EXISTS %s;\n",
		accounts[0], accounts[1], mariadbString(user), mariadbIdent(name))
	return err
}

func (mariadb) dump(name string) exec.Cmd {
	return exec.Cmd{Bin: exec.MariadbDump, Args: []string{
		"--no-defaults", "--user=root", "--single-transaction", "--quick", "--routines", "--triggers", "--events", "--hex-blob",
		"--default-character-set=utf8mb4", "--", name,
	}}
}

type postgres struct{}

func (postgres) system() []string { return []string{"postgres", "template0", "template1"} }

func (postgres) query(ctx context.Context, format string, args ...any) (string, error) {
	return sqlClient(ctx, exec.Cmd{
		Bin: exec.Psql, User: "postgres",
		Args: []string{"--no-psqlrc", "--quiet", "--no-align", "--tuples-only", "--field-separator=\t", "--set=ON_ERROR_STOP=1", "--dbname=postgres"},
	}, fmt.Sprintf(format, args...))
}

func (p postgres) list(ctx context.Context) ([]ops.DBInfo, error) {
	return parseSizes(p.query(ctx, "SELECT datname, pg_database_size(oid) FROM pg_database ORDER BY datname;"))
}

func (p postgres) hasDatabase(ctx context.Context, name string) (bool, error) {
	n, err := sqlCount(p.query(ctx, "SELECT count(*) FROM pg_database WHERE datname = %s;", pgString(name)))
	return n > 0, err
}

func (p postgres) userState(ctx context.Context, user string) (exists, managed bool, err error) {
	n, err := sqlCount(p.query(ctx, "SELECT count(*) FROM pg_roles WHERE rolname = %s;", pgString(user)))
	if err != nil || n == 0 {
		return false, false, err
	}
	n, err = sqlCount(p.query(ctx, `SELECT count(*) FROM pg_roles r WHERE rolname = %s AND NOT (rolsuper OR rolcreaterole OR rolcreatedb
OR rolreplication OR rolbypassrls OR EXISTS (SELECT 1 FROM pg_auth_members m WHERE m.member = r.oid));`, pgString(user)))
	return true, n == 1, err
}

func (p postgres) strangers(ctx context.Context, name, user string) (int, error) {
	// Rights of the role elsewhere count too: they would stop the removal of the role when the database is already gone.
	return sqlCount(p.query(ctx, `SELECT (SELECT count(*) FROM pg_database WHERE (datname = %[1]s) <> (pg_get_userbyid(datdba) = %[2]s))
+ (SELECT count(*) FROM pg_shdepend s JOIN pg_roles r ON r.oid = s.refobjid AND s.refclassid = 'pg_authid'::regclass
   WHERE r.rolname = %[2]s AND NOT EXISTS (SELECT 1 FROM pg_database d WHERE d.datname = %[1]s
     AND (s.dbid = d.oid OR s.dbid = 0 AND s.classid = 'pg_database'::regclass AND s.objid = d.oid)));`, pgString(name), pgString(user)))
}

// noStatementLog keeps a failing statement, and the password in it, out of the server log.
const noStatementLog = "SET log_min_error_statement = panic; SET log_statement = 'none'; SET log_min_duration_statement = -1;\n"

// create opens the database for connections only after PUBLIC has lost its rights.
func (p postgres) create(ctx context.Context, name, user, password string) error {
	if err := closePostgres(ctx); err != nil { // again, in case the installation was interrupted
		return err
	}
	_, err := p.query(ctx, noStatementLog+`CREATE ROLE %[2]s LOGIN PASSWORD %[3]s;
CREATE DATABASE %[1]s OWNER %[2]s TEMPLATE template0 ENCODING 'UTF8' ALLOW_CONNECTIONS false;
REVOKE ALL ON DATABASE %[1]s FROM PUBLIC;
ALTER DATABASE %[1]s ALLOW_CONNECTIONS true;
`, pgIdent(name), pgIdent(user), pgString(password))
	return err
}

func (p postgres) password(ctx context.Context, user, password string) error {
	_, err := p.query(ctx, noStatementLog+"ALTER ROLE %s PASSWORD %s;\n", pgIdent(user), pgString(password))
	return err
}

func (p postgres) drop(ctx context.Context, name, user string) error {
	_, err := p.query(ctx, "DROP DATABASE IF EXISTS %s WITH (FORCE);\nDROP ROLE IF EXISTS %s;\n", pgIdent(name), pgIdent(user))
	return err
}

// dump leaves out owners and grants, so the file loads as any database user.
func (postgres) dump(name string) exec.Cmd {
	return exec.Cmd{Bin: exec.PgDump, User: "postgres", Args: []string{
		"--no-password", "--no-owner", "--no-privileges", "--clean", "--if-exists", "--dbname=" + name,
	}}
}

// closePostgres keeps site users out of the maintenance databases, which are open to every role by default.
func closePostgres(ctx context.Context) error {
	_, err := postgres{}.query(ctx, "REVOKE ALL ON DATABASE postgres, template1 FROM PUBLIC;\n")
	return err
}
