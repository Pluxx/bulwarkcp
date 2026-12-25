package siteops

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
)

const (
	maxMatches    = 500
	maxSearchFile = 5 << 20
	maxLineText   = 200
	searchTime    = 45 * time.Second // below the timeout of the operation, so partial results arrive
)

var (
	skippedFolders = []string{"node_modules", ".git", "vendor"}
	errEnough      = errors.New("enough")
)

func Search(ctx context.Context, root *os.Root, in ops.FileSearchIn) (out ops.FileSearchOut, err error) {
	start, err := resolve(root, in.Path)
	if err != nil {
		return out, err
	}
	st, err := root.Lstat(start)
	if err != nil {
		return out, err
	}
	limited, cancel := context.WithTimeout(ctx, searchTime)
	defer cancel()
	out.Matches = []string{}
	size := 0
	add := func(match string) error {
		line, _ := json.Marshal(match)
		if size += len(line) + 1; size > maxReply || len(out.Matches) == maxMatches {
			return errEnough
		}
		out.Matches = append(out.Matches, match)
		return nil
	}
	if st.Mode().IsRegular() {
		err = searchFile(root, start, in.Text, add)
	} else {
		err = walk(limited, root, start, func(name string, e fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return nil //nolint:nilerr // an unreadable folder does not end the search
			case e.IsDir() && slices.Contains(skippedFolders, e.Name()):
				return fs.SkipDir
			case !e.Type().IsRegular():
				return nil
			}
			return searchFile(root, name, in.Text, add)
		})
	}
	if errors.Is(err, errEnough) || (limited.Err() != nil && ctx.Err() == nil) {
		out.Truncated, err = true, nil
	}
	return out, err
}

func searchFile(root *os.Root, name, text string, add func(string) error) error {
	f, st, err := openFile(root, name)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st.Size() > maxSearchFile {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSearchFile))
	if err != nil || bytes.IndexByte(data[:min(len(data), 8<<10)], 0) >= 0 || !bytes.Contains(data, []byte(text)) {
		return nil
	}
	lines := bufio.NewScanner(bytes.NewReader(data))
	lines.Buffer(nil, maxSearchFile+1)
	for number := 1; lines.Scan(); number++ {
		if at := bytes.Index(lines.Bytes(), []byte(text)); at >= 0 {
			if err := add(fmt.Sprintf("%s:%d:%s", printable(name), number, excerpt(lines.Text(), at))); err != nil {
				return err
			}
		}
	}
	return nil
}

// excerpt cuts a long line around the match.
func excerpt(line string, at int) string {
	if len(line) > maxLineText {
		from := max(0, min(at-maxLineText/4, len(line)-maxLineText))
		line = line[from : from+maxLineText]
	}
	return strings.TrimSpace(printable(line))
}
