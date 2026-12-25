package jobs

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// DatabaseAccess is what an application needs to sign in to one database.
type DatabaseAccess struct{ Name, User, Password string }

// DatabaseSwap points a copy of a site from the original's database to its own.
type DatabaseSwap struct{ From, To DatabaseAccess }

// databaseLine limits the replacement of names to settings about databases: a name is often the site's name too.
var databaseLine = regexp.MustCompile(`(?i)db|database|dsn|user`)

// Repoint replaces password, database name and user. Names only count as whole words on lines about databases,
// so domains such as shop.example stay as they are.
func Repoint(text string, swaps []DatabaseSwap) string {
	lines := strings.SplitAfter(text, "\n")
	for i, line := range lines {
		named := databaseLine.MatchString(line)
		for _, s := range swaps {
			if s.From.Password != "" {
				line = strings.ReplaceAll(line, s.From.Password, s.To.Password)
			}
			if !named {
				continue
			}
			line = replaceWord(line, s.From.Name, s.To.Name)
			if s.From.User != s.From.Name {
				line = replaceWord(line, s.From.User, s.To.User)
			}
		}
		lines[i] = line
	}
	return strings.Join(lines, "")
}

const wordEnds = "'\" \t\r\n=:/@?&#;,()[]{}<>"

// replaceWord replaces old where it stands alone. A following "://" makes it a scheme, not a name.
func replaceWord(line, old, next string) string {
	if old == "" {
		return line
	}
	var out strings.Builder
	done := 0
	for from := 0; ; {
		i := strings.Index(line[from:], old)
		if i < 0 {
			break
		}
		start, end := from+i, from+i+len(old)
		from = end
		if start > 0 && !strings.ContainsRune(wordEnds, rune(line[start-1])) {
			continue
		}
		if end < len(line) && (!strings.ContainsRune(wordEnds, rune(line[end])) || strings.HasPrefix(line[end:], "://")) {
			continue
		}
		out.WriteString(line[done:start])
		out.WriteString(next)
		done = end
	}
	out.WriteString(line[done:])
	return out.String()
}

const maxConfig = 2 << 20

// configNames are the files applications keep their database access in; .env.*.local is added from the listing.
var (
	configNames = []string{".env", ".env.local", "wp-config.php", "config/system/settings.php", "typo3conf/LocalConfiguration.php", "public/typo3conf/LocalConfiguration.php"}
	envLocal    = regexp.MustCompile(`\A\.env\..+\.local\z`)
)

// configFile is a config file that may exist. Key is its place independent of the Git release it is in.
type configFile struct{ Path, Key string }

// configFiles looks in the app folder, the document root and the folder above it, shared files and, with releases,
// every kept release, because a rollback brings its files back.
func configFiles(ctx context.Context, r *Run, site db.Site, releases bool) ([]configFile, error) {
	c, err := siteconf.Parse(site)
	if err != nil {
		return nil, err
	}
	docroot := path.Clean(c.Docroot)
	inRelease := strings.TrimPrefix(docroot, "current/")
	if docroot == "current" {
		inRelease = "."
	}
	bases := []configFile{{".", "."}, {docroot, docroot}, {path.Dir(docroot), path.Dir(docroot)}, {"current", "current"},
		{"shared", "shared"}, {path.Join("shared", inRelease), path.Join("shared", inRelease)}}
	if releases {
		list, err := r.Agent.SiteReleases(ctx, ops.SiteReleasesIn{Name: site.Name})
		if err != nil {
			return nil, err
		}
		for _, id := range list.Releases {
			for _, sub := range []string{".", inRelease, path.Dir(inRelease)} {
				bases = append(bases, configFile{path.Join("releases", id, sub), path.Join("current", sub)})
			}
		}
	}
	var out []configFile
	seen := map[string]bool{}
	for _, base := range bases {
		if seen[base.Path] {
			continue
		}
		seen[base.Path] = true
		list, err := r.Agent.FileList(ctx, ops.FileListIn{Site: site.Name, Path: base.Path})
		if code := ops.ErrorCode(err); code == "not_found" || code == "invalid" {
			continue
		} else if err != nil {
			return nil, err
		}
		names := []string{}
		for _, name := range configNames {
			first, _, _ := strings.Cut(name, "/")
			// A cut-off listing proves nothing, so the file itself is asked for later.
			if list.Truncated || slices.ContainsFunc(list.Entries, func(e ops.FileEntry) bool { return e.Name == first }) {
				names = append(names, name)
			}
		}
		for _, e := range list.Entries {
			if envLocal.MatchString(e.Name) && !e.Dir {
				names = append(names, e.Name)
			}
		}
		for _, name := range names {
			out = append(out, configFile{path.Join(base.Path, name), path.Join(base.Key, name)})
		}
	}
	return out, nil
}

// readConfig returns found=false for a file that doesn't exist.
func readConfig(ctx context.Context, r *Run, site, file string) (data []byte, etag string, found bool, err error) {
	for {
		res, err := r.Agent.FileRead(ctx, ops.FileReadIn{Site: site, Path: file, Offset: int64(len(data)), Length: 512 << 10})
		if ops.ErrorCode(err) == "not_found" {
			return nil, "", false, nil
		}
		if err != nil {
			return nil, "", false, err
		}
		if res.Size > maxConfig {
			return nil, "", false, fmt.Errorf("%s is larger than %d MB", file, maxConfig>>20)
		}
		etag, data = res.ETag, append(data, res.Data...)
		if len(res.Data) == 0 || int64(len(data)) >= res.Size {
			return data, etag, true, nil
		}
	}
}

func writeConfig(ctx context.Context, r *Run, site, file, etag string, data []byte) error {
	const chunk = 512 << 10
	for offset := 0; ; offset += chunk {
		end := min(offset+chunk, len(data))
		final := end == len(data)
		if _, err := r.Agent.FileWrite(ctx, ops.FileWriteIn{Site: site, Path: file, Offset: int64(offset), Final: final, ETag: etag, Data: data[offset:end]}); err != nil {
			return err
		}
		if final {
			return nil
		}
	}
}

// repointFiles changes the database access in the config files of a copy and reports how many it changed. A file
// that can't be changed is removed, so that the copy never keeps a way into the original's database.
func repointFiles(ctx context.Context, r *Run, site db.Site, swaps []DatabaseSwap) (int, error) {
	files, err := configFiles(ctx, r, site, true)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, f := range files {
		data, etag, found, err := readConfig(ctx, r, site.Name, f.Path)
		if err != nil {
			return changed, removeConfig(ctx, r, site.Name, f.Path, err)
		}
		next := Repoint(string(data), swaps)
		if !found || next == string(data) {
			continue
		}
		if err := writeConfig(ctx, r, site.Name, f.Path, etag, []byte(next)); err != nil {
			return changed, removeConfig(ctx, r, site.Name, f.Path, err)
		}
		r.Printf("Pointed %s at the copy's database", f.Path)
		changed++
	}
	return changed, nil
}

func removeConfig(ctx context.Context, r *Run, site, file string, cause error) error {
	_, err := r.Agent.FileDelete(context.WithoutCancel(ctx), ops.FileDeleteIn{Site: site, Path: file})
	if err != nil {
		return fmt.Errorf("%s could not be changed or removed and still points at the original's database: %w", file, cause)
	}
	return fmt.Errorf("%s could not be changed, so it was removed from the copy: %w", file, cause)
}

// liveConfig holds the config files a push must not replace, by key.
type liveConfig map[string][]byte

func saveConfig(ctx context.Context, r *Run, site db.Site) (liveConfig, error) {
	files, err := configFiles(ctx, r, site, false)
	if err != nil {
		return nil, err
	}
	saved := liveConfig{}
	for _, f := range files {
		data, _, found, err := readConfig(ctx, r, site.Name, f.Path)
		if err != nil {
			return nil, err
		}
		if found {
			saved[f.Key] = data
		}
	}
	return saved, nil
}

// restore puts the saved files back and removes config files that only the pushed copy has.
func (saved liveConfig) restore(ctx context.Context, r *Run, site db.Site) error {
	files, err := configFiles(ctx, r, site, true)
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, f := range files {
		data, etag, found, err := readConfig(ctx, r, site.Name, f.Path)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		done[f.Key] = true
		keep, ours := saved[f.Key]
		switch {
		case !ours:
			if _, err := r.Agent.FileDelete(ctx, ops.FileDeleteIn{Site: site.Name, Path: f.Path}); err != nil {
				return err
			}
		case string(keep) != string(data):
			if err := writeConfig(ctx, r, site.Name, f.Path, etag, keep); err != nil {
				return err
			}
		}
	}
	for key, data := range saved {
		if done[key] {
			continue
		}
		if strings.HasPrefix(key, "current/") { // its release is gone with the old files
			r.Printf("%s was not restored; it is in the folder with the previous files", key)
			continue
		}
		if dir := path.Dir(key); dir != "." {
			if _, err := r.Agent.FileMkdir(ctx, ops.FileMkdirIn{Site: site.Name, Path: dir}); err != nil {
				return err
			}
		}
		if err := writeConfig(ctx, r, site.Name, key, "", data); err != nil {
			return err
		}
	}
	return nil
}
