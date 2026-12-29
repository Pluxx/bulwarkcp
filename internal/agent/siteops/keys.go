package siteops

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

// Keys for the Git repositories of a workspace, one per project: GitHub takes each deploy key for a single repository only. They lie
// in .ssh of its home folder, where its agents can use them. root is that home folder.

const (
	keyFolder   = ".ssh"
	keyPrefix   = keyFolder + "/project_" // so that no name is one that ssh or sshd knows
	maxKeys     = 200
	maxKeyBytes = 4 << 10
)

// ListKeys leaves out what is no key. The workspace can write these files, so nothing in them is certain.
func ListKeys(_ context.Context, root *os.Root, _ ops.CodingKeyListIn) (out ops.CodingKeyListOut, err error) {
	out.Keys = []ops.ProjectKey{}
	d, err := openDir(root, keyFolder)
	if isMissing(err) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer d.Close()
	entries, err := d.ReadDir(maxEntries)
	if err != nil && !errors.Is(err, io.EOF) {
		return out, err
	}
	for _, e := range entries {
		name, ours := strings.CutPrefix(keyFolder+"/"+e.Name(), keyPrefix)
		name, public := strings.CutSuffix(name, ".pub")
		if !ours || !public || validate.ProjectKeyName(name) != nil {
			continue
		}
		if text, err := readKey(root, keyPrefix+name+".pub"); err == nil && PublicKeyLine(text) != "" {
			out.Keys = append(out.Keys, ops.ProjectKey{Name: name, Public: PublicKeyLine(text)})
		}
		if len(out.Keys) == maxKeys {
			break
		}
	}
	slices.SortFunc(out.Keys, func(a, b ops.ProjectKey) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// PublicKeyLine is the key alone, without a comment or options that somebody wrote into the file. Empty if it is none.
func PublicKeyLine(text string) string {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(text)) //nolint:dogsled // only the key counts
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

func readKey(root *os.Root, name string) (string, error) {
	f, _, err := openFile(root, name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxKeyBytes))
	return string(data), err
}

// CreateKey refuses a name that is taken: the key may be in use.
func CreateKey(_ context.Context, root *os.Root, in ops.CodingKeyCreateIn) (out ops.CodingKeyCreateOut, err error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return out, err
	}
	comment := in.Workspace + "-" + in.Name
	block, err := ssh.MarshalPrivateKey(private, comment)
	if err != nil {
		return out, err
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		return out, err
	}
	out.Public = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + " " + comment
	if err := root.Mkdir(keyFolder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return out, err
	}
	name := keyPrefix + in.Name
	if err := newKeyFile(root, name, pem.EncodeToMemory(block), 0o600); err != nil {
		return out, err
	}
	if err := newKeyFile(root, name+".pub", []byte(out.Public+"\n"), 0o644); err != nil {
		return out, errors.Join(err, root.Remove(name))
	}
	return out, nil
}

func newKeyFile(root *os.Root, name string, data []byte, mode fs.FileMode) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if errors.Is(err, fs.ErrExist) {
		return proto.Errorf("conflict", "there is a key with this name already")
	}
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, root.Remove(name))
	}
	return nil
}

func DeleteKey(_ context.Context, root *os.Root, in ops.CodingKeyDeleteIn) (struct{}, error) {
	var problems []error
	for _, name := range []string{keyPrefix + in.Name, keyPrefix + in.Name + ".pub"} {
		if err := root.Remove(name); err != nil && !isMissing(err) {
			problems = append(problems, err)
		}
	}
	return struct{}{}, errors.Join(problems...)
}

func isMissing(err error) bool {
	coded, ok := errors.AsType[*proto.Error](err)
	return errors.Is(err, fs.ErrNotExist) || ok && coded.Code == "not_found"
}
