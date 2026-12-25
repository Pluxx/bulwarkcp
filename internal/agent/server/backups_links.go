package server

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
)

// withoutBrokenLinks copies a tar stream and leaves out links without a target: a link that a site replaced while restic read it. tar
// can't create one and would report the whole restore as failed.
func withoutBrokenLinks(to io.Writer, from io.Reader) (dropped int, err error) {
	in, out := tar.NewReader(from), tar.NewWriter(to)
	for {
		header, err := in.Next()
		if errors.Is(err, io.EOF) {
			if _, err := io.Copy(io.Discard, from); err != nil { // the padding; restic must not find the pipe closed
				return dropped, fmt.Errorf("read the backup: %w", err)
			}
			return dropped, out.Close()
		}
		if err != nil {
			return dropped, fmt.Errorf("read the backup: %w", err)
		}
		if header.Typeflag == tar.TypeSymlink && header.Linkname == "" {
			dropped++
			continue
		}
		if err := out.WriteHeader(header); err != nil {
			return dropped, fmt.Errorf("pass on %q: %w", header.Name, err)
		}
		if _, err := io.Copy(out, in); err != nil { //nolint:gosec // restoreBound limits what is unpacked
			return dropped, fmt.Errorf("pass on %q: %w", header.Name, err)
		}
	}
}
