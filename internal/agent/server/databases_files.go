package server

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/lazyre"
)

func init() {
	Helpers["db-dump-file"] = dumpFileHelper
	Helpers["db-import"] = importHelper
}

func siteUser(site string) string { return "s_" + site }

func sitePath(site string) string { return "/srv/sites/" + site }

func checkSite(site string) error {
	_, err := user.Lookup(siteUser(site))
	if err != nil || !exists(sitePath(site)) {
		return proto.Errorf("not_found", "there is no site named %s", site)
	}
	return nil
}

// pipe connects two processes and waits for both.
func pipe(from func(io.Writer) error, to func(io.Reader) error) error {
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := to(r)
		r.CloseWithError(errors.Join(errors.New("the receiving process ended"), err))
		done <- err
	}()
	err := from(w)
	w.CloseWithError(err)
	if received := <-done; !errors.Is(received, err) {
		err = errors.Join(err, received)
	}
	return err
}

// meter reports the amount of data every few seconds.
type meter struct {
	io.Reader
	total  int64
	next   time.Time
	report func(total int64)
}

func (m *meter) Read(p []byte) (int, error) {
	n, err := m.Reader.Read(p)
	m.total += int64(n)
	if now := time.Now(); now.After(m.next) {
		if !m.next.IsZero() {
			m.report(m.total)
		}
		m.next = now.Add(3 * time.Second)
	}
	return n, err
}

// writeDump streams a dump to a helper that runs as the site user, because the site controls the backups folder. The file
// gets its final name only when the dump is complete.
func writeDump(ctx context.Context, site, file string, dump exec.Cmd) error {
	helper := func(ctx context.Context, action string, stdin io.Reader) error {
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"db-dump-file", action, file}, User: siteUser(site), Stdin: stdin})
		return err
	}
	err := pipe(func(w io.Writer) error {
		dump.Stdout = w
		_, err := exec.Run(ctx, dump)
		return databaseError(err)
	}, func(r io.Reader) error {
		return helper(ctx, "write", &meter{Reader: r, report: func(n int64) { progress(ctx, "%d MB dumped", n>>20) }})
	})
	if err == nil {
		err = helper(ctx, "commit", nil)
	}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return errors.Join(err, helper(cleanup, "discard", nil))
	}
	return nil
}

func dumpFileHelper(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: db-dump-file write|commit|discard <file>")
	}
	part := args[1] + ".part"
	switch args[0] {
	case "write":
		return compress(part, os.Stdin)
	case "commit":
		return os.Rename(part, args[1]) //nolint:forbidigo // runs as the site user
	case "discard":
		if err := os.Remove(part); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return errors.New("unknown action")
}

func compress(file string, r io.Reader) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	z := gzip.NewWriter(f)
	_, err = io.Copy(z, r)
	return errors.Join(err, z.Close(), f.Sync(), f.Close())
}

// importDump gives the whole job to a unit that runs as the site user: a dump can contain client commands that read files
// or start programs, so neither the file nor the client may touch the agent.
func importDump(ctx context.Context, in ops.DBImportIn) error {
	release, err := exec.Hold(ctx, exec.PackageUnit, logLines(ctx)) // an update could end the import halfway
	if err != nil {
		return err
	}
	defer release()
	job, err := json.Marshal(in) //nolint:gosec // the password goes to stdin of the helper
	if err != nil {
		return err
	}
	_, err = exec.Host(ctx, exec.Cmd{
		Bin: exec.Self, Args: []string{"db-import"}, Stdin: bytes.NewReader(job), Log: logLines(ctx),
	}, importSandbox(in.Site, in.Engine)...)
	return shortened(err, func(output string) string {
		return keepLines(output, func(line string) string {
			if strings.HasSuffix(line, importedSuffix) {
				return ""
			}
			return line
		})
	})
}

// importSandbox is that of the site's own commands, because a dump may turn the client into one.
func importSandbox(site, engine string) []string {
	props := append(siteops.ReadingSandbox(site), "RestrictSUIDSGID=yes", "MemoryMax=1G", "TasksMax=64", "RuntimeMaxSec=3600",
		"RestrictAddressFamilies=") // empties the list of the sandbox
	if engine == "postgresql" {
		// Password sign-in works over TCP only: Ubuntu's pg_hba.conf compares user names on the socket.
		return append(props, "RestrictAddressFamilies=AF_UNIX AF_INET", "IPAddressDeny=any", "IPAddressAllow=127.0.0.1")
	}
	return append(props, "RestrictAddressFamilies=AF_UNIX", "PrivateNetwork=yes")
}

const importedSuffix = " % imported"

func importHelper(args []string) error {
	if err := protectHelper(); err != nil { // it gets the password
		return err
	}
	var in ops.DBImportIn
	input := json.NewDecoder(os.Stdin)
	if err := input.Decode(&in); err != nil {
		return err
	}
	ctx, stop := helperContext()
	defer stop()
	if len(args) == 1 && args[0] == "stdin" { // the dump follows the job
		source, err := decompress(io.MultiReader(input.Buffered(), os.Stdin))
		if err != nil {
			return err
		}
		return loadDump(ctx, in, source)
	}
	// O_NONBLOCK: a named pipe must not block the open.
	f, err := os.OpenFile(sitePath(in.Site)+"/"+in.Path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", in.Path)
	}
	source, err := decompress(&meter{Reader: f, report: func(n int64) {
		fmt.Printf("%d%s\n", n*100/max(st.Size(), 1), importedSuffix)
	}})
	if err != nil {
		return fmt.Errorf("%s: %w", in.Path, err)
	}
	return loadDump(ctx, in, source)
}

func loadDump(ctx context.Context, in ops.DBImportIn, source io.Reader) error {
	return pipe(func(w io.Writer) error {
		if in.Engine == "mariadb" {
			return stripDefiners(w, source)
		}
		if !psqlRestricts(ctx) { // a dump of the site could otherwise run commands
			return proto.Errorf("conflict", "the installed psql is too old to load dumps safely. Install the updates of the server first")
		}
		return restrictDump(w, source, rand.Text())
	}, func(r io.Reader) error {
		client := importClient(in)
		client.Stdin, client.Stdout = r, io.Discard
		_, err := exec.Run(ctx, client)
		return databaseError(err)
	})
}

func importClient(in ops.DBImportIn) exec.Cmd {
	if in.Engine == "postgresql" {
		return exec.Cmd{Bin: exec.Psql, Env: []string{"PGPASSWORD=" + in.Password}, Args: []string{
			"--no-psqlrc", "--quiet", "--set=ON_ERROR_STOP=1", "--no-password", "--host=127.0.0.1", "--username=" + in.User, "--dbname=" + in.Name,
		}}
	}
	// --binary-mode also switches off client commands such as "\!" and "source".
	return exec.Cmd{Bin: exec.Mariadb, Env: []string{"MYSQL_PWD=" + in.Password}, Args: []string{
		"--no-defaults", "--batch", "--binary-mode", "--local-infile=0", "--default-character-set=utf8mb4",
		"--protocol=socket", "--user=" + in.User, "--", in.Name,
	}}
}

// psqlRestricts asks for the mode that newer versions of psql have for dumps of others. Without it the sandbox has to do.
func psqlRestricts(ctx context.Context) bool {
	help, err := exec.Run(ctx, exec.Cmd{Bin: exec.Psql, Args: []string{"--no-psqlrc", "--help=commands"}})
	return err == nil && strings.Contains(help, `\restrict `)
}

var (
	dumpRestricts   = lazyre.New(`^\\restrict ([0-9A-Za-z]+)\r?\n?$`)
	dumpUnrestricts = lazyre.New(`^\\unrestrict ([0-9A-Za-z]+)\r?\n?$`)
)

// restrictDump puts psql into the mode in which it follows no commands such as "\!", which starts programs, or "\copy". The key that would
// end it stays unknown to the dump. pg_dump does the same with a key of its own; its two lines become empty, because the mode doesn't
// nest. They only count where pg_dump writes them: after comments, and with the same key at the end.
func restrictDump(w io.Writer, r io.Reader, key string) error {
	if key != "" {
		if _, err := fmt.Fprintf(w, "\\restrict %s\n", key); err != nil {
			return err
		}
	}
	atTop, own := true, ""
	return eachLine(r, func(line []byte, start bool) error {
		if !start {
			_, err := w.Write(line)
			return err
		}
		if m := dumpRestricts.FindSubmatch(line); m != nil && atTop && own == "" {
			own, line = string(m[1]), []byte("\n")
		} else if m := dumpUnrestricts.FindSubmatch(line); m != nil && string(m[1]) == own {
			own, line, atTop = "", []byte("\n"), true // another dump may follow in the same file
		} else if text := bytes.TrimSpace(line); len(text) > 0 && !bytes.HasPrefix(text, []byte("--")) {
			atTop = false
		}
		_, err := w.Write(line)
		return err
	})
}

// decompress looks at the content, not at the file name.
func decompress(r io.Reader) (io.Reader, error) {
	buffered := bufio.NewReaderSize(r, 64<<10)
	if magic, _ := buffered.Peek(2); !bytes.Equal(magic, []byte{0x1f, 0x8b}) {
		return buffered, nil
	}
	return gzip.NewReader(buffered)
}

// definer matches the clause in the lines that mysqldump, mariadb-dump and phpMyAdmin write.
var definer = lazyre.New("(?i)^(\\s*(?:CREATE\\b|/\\*M?!\\d{5,6}\\b)[^'\"]*?)\\bDEFINER\\s*=\\s*(?:`[^`]*`|'[^']*'|\\w+)@(?:`[^`]*`|'[^']*'|[\\w.%]+)")

// stripDefiners removes DEFINER clauses, because naming another user needs a right that site users don't have. Views, triggers
// and routines then belong to the importing user. Only the start of a line is checked: rows can be longer than memory.
func stripDefiners(w io.Writer, r io.Reader) error {
	return eachLine(r, func(line []byte, start bool) error {
		if start {
			line = definer.ReplaceAll(line, []byte("$1"))
		}
		_, err := w.Write(line)
		return err
	})
}

// eachLine passes long lines on in parts; start is true for the first one.
func eachLine(r io.Reader, do func(part []byte, start bool) error) error {
	lines := bufio.NewReaderSize(r, 64<<10)
	start := true
	for {
		chunk, err := lines.ReadSlice('\n')
		if err := do(chunk, start); err != nil {
			return err
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return err
		}
		start = err == nil
	}
}
