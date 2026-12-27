package server

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/render"
)

const (
	packPrefix = "bulwarkcp-pack-"
	// Limits of a package, compressed and unpacked.
	maxPackFile    = 64 << 20
	maxPackContent = 128 << 20
	maxPackEntries = 100
	maxPackText    = 64 << 10 // of the control file and the manifest
)

// packManifest is the part of a pack's manifest.json that the agent needs.
type packManifest struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
	Program  string `json:"program"`
}

func parseManifest(text []byte, name string) (m packManifest, err error) {
	if err := json.Unmarshal(text, &m); err != nil {
		return m, fmt.Errorf("manifest.json: %w", err)
	}
	if m.Name != name || m.Program != packPrefix+name || validate.PanelVersion(m.Version) != nil || m.Protocol < 1 {
		return packManifest{}, errors.New("manifest.json: not that of this pack")
	}
	return m, nil
}

// checkPack looks into a package before dpkg does, because a package is root at the moment it is installed. It describes what a pack
// may have; everything else is refused. The file must lie where only root can change it. dpkg-deb takes the package apart, so that
// there is one opinion about what is in it.
func checkPack(ctx context.Context, file, name string) (m packManifest, err error) {
	var control map[string]string
	err = readPart(ctx, file, "--ctrl-tarfile", maxPackText*4, func(r io.Reader) (err error) {
		control, err = checkPackControl(r, name)
		return err
	})
	if err == nil {
		err = readPart(ctx, file, "--fsys-tarfile", maxPackContent, func(r io.Reader) (err error) {
			m, err = checkPackFiles(r, name)
			return err
		})
	}
	if err == nil && (m.Version != control["Version"] || control[protocolField] != strconv.Itoa(m.Protocol)) {
		err = errors.New("its description and its manifest name different versions or protocols")
	}
	if err != nil {
		if ctx.Err() != nil {
			return packManifest{}, ctx.Err()
		}
		return packManifest{}, proto.Errorf("invalid", "this is no pack that can be installed: %v", err)
	}
	return m, nil
}

// readPart passes on a part of a package, as a tar archive.
func readPart(ctx context.Context, file, part string, limit int64, read func(io.Reader) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var refused error
	err := pipe(func(w io.Writer) error {
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.DpkgDeb, Args: []string{part, file}, Stdout: w})
		return err
	}, func(r io.Reader) error {
		in := &io.LimitedReader{R: r, N: limit}
		if refused = read(in); refused == nil {
			_, refused = io.Copy(io.Discard, in) // dpkg-deb would fail without a reader
		}
		if refused == nil && in.N <= 0 {
			refused = errors.New("it is too large")
		}
		if refused != nil {
			cancel()
		}
		return refused
	})
	if refused != nil {
		return refused
	}
	return err
}

func checkPackControl(r io.Reader, name string) (fields map[string]string, err error) {
	var control string
	err = eachEntry(r, func(h *tar.Header, content io.Reader) error {
		switch file := strings.TrimPrefix(h.Name, "./"); {
		case h.Typeflag == tar.TypeDir && (file == "" || file == "."):
			return nil
		case h.Typeflag == tar.TypeReg && file == "md5sums":
			return nil
		case h.Typeflag == tar.TypeReg && file == "control":
			text, err := readText(content)
			control = string(text)
			return err
		default: // scripts, triggers, configuration files, questions of debconf
			return fmt.Errorf("it has %q, and a pack may not have more than a description of itself", h.Name)
		}
	})
	if err != nil {
		return nil, err
	}
	return checkControl(control, name)
}

// packFields are all that a pack may say about itself. Missing on purpose: Pre-Depends, Replaces, Conflicts, Breaks, Provides, Essential
// and Protected, which reach into other packages or keep the pack from being removed.
var packFields = []string{
	"Package", "Version", "Architecture", "Maintainer", "Installed-Size", "Section", "Priority", "Homepage", "Description", "Depends", protocolField,
}

// protocolField also stands in the package index, which has no manifest.
const protocolField = "Bulwarkcp-Protocol"

// packNeeds may have no version: a panel that goes back to an earlier one must not fail because of a pack. The protocol decides instead.
var packNeeds = []string{panelPackage, "ca-certificates"}

func checkControl(text, name string) (fields map[string]string, err error) {
	fields, err = strictControl(text)
	if err != nil {
		return nil, err
	}
	switch {
	case fields["Package"] != packPrefix+name:
		return nil, fmt.Errorf("it is the package %q", fields["Package"])
	case fields["Architecture"] != runtime.GOARCH:
		return nil, fmt.Errorf("it is for %q, and this server is %s", fields["Architecture"], runtime.GOARCH)
	case validate.PanelVersion(fields["Version"]) != nil:
		return nil, fmt.Errorf("it has the version %q", fields["Version"])
	}
	if needs := fields["Depends"]; needs != "" {
		for need := range strings.SplitSeq(needs, ",") {
			if !slices.Contains(packNeeds, strings.TrimSpace(need)) {
				return nil, fmt.Errorf("it depends on %q", strings.TrimSpace(need))
			}
		}
	}
	return fields, nil
}

var controlField = lazyre.New(`\A([A-Za-z0-9-]+):[ \t]*(.*)\z`)

// strictControl refuses what dpkg could read in another way than this.
func strictControl(text string) (map[string]string, error) {
	// For dpkg other characters end a line, too, such as the end-of-file mark of MS-DOS.
	if i := strings.IndexFunc(text, func(r rune) bool { return r != '\n' && (r < ' ' || r > '~') }); i >= 0 {
		return nil, fmt.Errorf("its control file has the character %q", text[i])
	}
	fields := map[string]string{}
	last := ""
	for line := range strings.SplitSeq(strings.TrimRight(text, "\n"), "\n") {
		if strings.HasPrefix(line, " ") && last == "Description" {
			continue
		}
		m := controlField.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("its control file has the line %q", line)
		}
		if _, twice := fields[m[1]]; twice || !slices.Contains(packFields, m[1]) {
			return nil, fmt.Errorf("its control file has the field %q", m[1])
		}
		last = m[1]
		fields[last] = strings.TrimSpace(m[2])
	}
	return fields, nil
}

// checkPackFiles returns the manifest of a pack whose files all lie where they belong.
func checkPackFiles(r io.Reader, name string) (m packManifest, err error) {
	folder, docs := render.PackFolder(name), "/usr/share/doc/"+packPrefix+name
	var manifest []byte
	seen := map[string]bool{}
	err = eachEntry(r, func(h *tar.Header, content io.Reader) error {
		file, ok := entryPath(h)
		if !ok || seen[file] {
			return fmt.Errorf("it has the path %q", h.Name)
		}
		seen[file] = true
		if h.Typeflag == tar.TypeDir {
			if h.Mode != 0o755 || !leadsTo(file, folder) && !leadsTo(file, docs) {
				return fmt.Errorf("it has the folder %q with the mode %o", h.Name, h.Mode)
			}
			return nil
		}
		if path.Dir(file) != folder && path.Dir(file) != docs {
			return fmt.Errorf("it has the file %q", h.Name)
		}
		if wanted := int64(0o644); h.Mode != wanted && file != render.PackProgram(name) || file == render.PackProgram(name) && h.Mode != 0o755 {
			return fmt.Errorf("%q has the mode %o", h.Name, h.Mode)
		}
		if file == folder+"/manifest.json" {
			manifest, err = readText(content)
			return err
		}
		return nil
	})
	if err != nil {
		return m, err
	}
	if !seen[render.PackProgram(name)] || manifest == nil {
		return m, errors.New("its program or its manifest is missing")
	}
	return parseManifest(manifest, name)
}

// eachEntry allows files and folders of root, and nothing else that tar knows: links, devices, extensions.
func eachEntry(r io.Reader, check func(*tar.Header, io.Reader) error) error {
	in := tar.NewReader(r)
	for range maxPackEntries {
		h, err := in.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		owned := h.Uid == 0 && h.Gid == 0 && (h.Uname == "" || h.Uname == "root") && (h.Gname == "" || h.Gname == "root")
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir || h.Linkname != "" || len(h.PAXRecords) > 0 || !owned {
			return fmt.Errorf("%q is not a plain file or folder of root", h.Name)
		}
		if h.Typeflag == tar.TypeDir && h.Size != 0 {
			return fmt.Errorf("the folder %q has content", h.Name)
		}
		if err := check(h, in); err != nil {
			return err
		}
	}
	return errors.New("it has too many files")
}

// entryPath returns the absolute path of an entry that is written in the one usual way.
func entryPath(h *tar.Header) (string, bool) {
	rest, ok := strings.CutPrefix(h.Name, "./")
	if h.Typeflag == tar.TypeDir {
		rest = strings.TrimSuffix(rest, "/")
	}
	file := "/" + rest
	return file, ok && path.Clean(file) == file && !strings.ContainsFunc(rest, func(c rune) bool { return c <= ' ' || c > '~' || c == '\\' })
}

// leadsTo reports whether a folder is target or one above it.
func leadsTo(folder, target string) bool {
	return folder == target || strings.HasPrefix(target, strings.TrimSuffix(folder, "/")+"/")
}

func readText(r io.Reader) ([]byte, error) {
	text, err := io.ReadAll(io.LimitReader(r, maxPackText+1))
	if err == nil && len(text) > maxPackText {
		err = errors.New("a text in it is too long")
	}
	return text, err
}
