package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

// siteLogTime is shorter than the operations that use it, so that they answer with what they have.
const siteLogTime = 45 * time.Second

// askSiteLogs has the logs of a site read in the same sandbox as those of the log check, one site after the other.
func (a *Agent) askSiteLogs(ctx context.Context, helper, site string, in, out any) error {
	if _, err := siteUserOf(site); err != nil {
		return err
	}
	unlock, err := a.locks.lock(ctx, "site-logs")
	if err != nil {
		return err
	}
	defer unlock()
	answer := &limitedBuffer{max: proto.MaxFrame}
	if err := runService(ctx, helper, in, answer, logLines(ctx), logSandboxOf([]ops.LogSite{{Name: site}})); err != nil {
		return fmt.Errorf("read the logs of %s: %w", site, err)
	}
	if err := proto.Decode(answer.Bytes(), out); err != nil {
		return fmt.Errorf("read the logs of %s: %w", site, err)
	}
	return nil
}

func siteLogHelper[I interface{ Validate() error }, O any](run func(context.Context, I) (O, error)) func([]string) error {
	return func([]string) error {
		var in I
		if err := json.NewDecoder(io.LimitReader(os.Stdin, proto.MaxFrame)).Decode(&in); err != nil {
			return err
		}
		if err := in.Validate(); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), siteLogTime)
		defer cancel()
		out, err := run(ctx, in)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(out)
	}
}

func openSiteLogs(site string) (*os.Root, error) {
	dir, err := os.OpenRoot(render.SitesDir + site + "/logs")
	if err != nil {
		return nil, err
	}
	if err := ownedBy(dir, 0); err != nil { // otherwise the site could put anything there
		dir.Close()
		return nil, err
	}
	return dir, nil
}

// foldIDs replaces what differs from one request or release to the next: numbers, UUIDs, hashes and tokens.
func foldIDs(out, s []byte, number, id string) []byte {
	for i := 0; i < len(s); {
		if !alnum(s[i]) {
			out = append(out, s[i])
			i++
			continue
		}
		if len(s)-i >= 36 && isUUID(s[i:i+36]) {
			out = append(out, id...)
			i += 36
			continue
		}
		end := i
		for end < len(s) && alnum(s[end]) {
			end++
		}
		switch digits, isID := idLike(s[i:end]); {
		case digits:
			out = append(out, number...)
		case isID:
			out = append(out, id...)
		default:
			out = foldLongNumbers(out, s[i:end], number)
		}
		i = end
	}
	return out
}

// foldLongNumbers makes order12345 the same as order67890, but keeps names such as sha256 and Http404.
func foldLongNumbers(out, word []byte, number string) []byte {
	for i := 0; i < len(word); {
		end := i
		for end < len(word) && word[end] >= '0' && word[end] <= '9' {
			end++
		}
		switch {
		case end-i >= 4:
			out = append(out, number...)
		case end > i:
			out = append(out, word[i:end]...)
		default:
			out = append(out, word[i])
			end = i + 1
		}
		i = end
	}
	return out
}

func alnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func isUUID(s []byte) bool {
	for i, c := range s {
		if dash := i == 8 || i == 13 || i == 18 || i == 23; dash != (c == '-') || !dash && !isHex(c) {
			return false
		}
	}
	return true
}

func idLike(run []byte) (digits, id bool) {
	n, hex := 0, true
	for _, c := range run {
		if c >= '0' && c <= '9' {
			n++
		}
		hex = hex && isHex(c)
	}
	return n == len(run), hex && n > 0 && len(run) >= 8 || n > 1 && len(run) >= 16
}

func cutBytes(b []byte, sep string) (before []byte) {
	before, _, _ = bytes.Cut(b, []byte(sep))
	return before
}
