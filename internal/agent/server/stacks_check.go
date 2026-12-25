package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/validate"
)

// checkBeforeStart runs as the stack user, before Docker opens the project's paths and ports.
func checkBeforeStart(ctx context.Context, home string) error {
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	project, err := root.ReadFile(composeFile)
	if err != nil {
		return err
	}
	// Checked again: the file may come from a version with weaker rules.
	paths, err := validate.ComposePaths(string(project))
	if err != nil {
		return fmt.Errorf("compose: %w", err)
	}
	ports, err := validate.ComposePorts(string(project))
	if err != nil {
		return fmt.Errorf("compose: %w", err)
	}
	if err := freePorts(ports, os.Geteuid(), "/proc/net"); err != nil {
		return err
	}
	if err := stopParents(ctx, home, paths); err != nil {
		return err
	}
	return plainPaths(home, paths)
}

// plainPaths refuses links in any part of a path. The rules for projects keep a running container from adding one between
// this check and the moment Docker mounts the path; see also stopParents.
func plainPaths(home string, paths []string) error {
	dir, err := unix.Open(home, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	for _, p := range paths {
		fd, err := unix.Openat2(dir, p, &unix.OpenHow{
			Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
		})
		switch {
		case errors.Is(err, unix.ENOENT): // Docker creates it
		case errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EXDEV):
			return fmt.Errorf("./%s is or contains a link, which could lead out of the project; replace it with a real file or folder", p)
		case err != nil:
			return fmt.Errorf("open ./%s: %w", p, err)
		default:
			unix.Close(fd)
		}
	}
	return nil
}

// stopParents stops containers of the previous version that have a folder above one of the paths, and could put a link there.
func stopParents(ctx context.Context, home string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	list, err := dockerContainers(ctx, nil)
	if err != nil {
		return err
	}
	for _, c := range list {
		for _, m := range c.Mounts {
			if m.Type == "bind" && holdsOne(m.Source, home, paths) {
				if err := stopContainer(ctx, c.ID); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

func holdsOne(folder, home string, paths []string) bool {
	for _, p := range paths {
		if strings.HasPrefix(home+"/"+p, strings.TrimSuffix(folder, "/")+"/") {
			return true
		}
	}
	return false
}

// freePorts names who already listens on a port. Docker would start anyway, but nobody could reach the app.
func freePorts(ports []publishedPort, uid int, procNet string) error {
	if len(ports) == 0 {
		return nil
	}
	for _, protocol := range []string{"tcp", "udp"} {
		for _, name := range []string{protocol, protocol + "6"} {
			f, err := os.Open(filepath.Join(procNet, name))
			if errors.Is(err, os.ErrNotExist) { // IPv6 is off
				continue
			}
			if err != nil {
				return err
			}
			err = otherListener(bufio.NewScanner(f), protocol, ports, uid)
			f.Close()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// otherListener reads /proc/net/tcp or udp: number, local address, remote address, state, queues, timer, retransmits, uid.
func otherListener(lines *bufio.Scanner, protocol string, ports []publishedPort, uid int) error {
	listening := map[string]string{"tcp": "0A", "udp": "07"}[protocol]
	for lines.Scan() {
		f := strings.Fields(lines.Text())
		if len(f) < 8 || f[3] != listening {
			continue
		}
		_, hex, _ := strings.Cut(f[1], ":")
		port, err1 := strconv.ParseUint(hex, 16, 16)
		owner, err2 := strconv.Atoi(f[7])
		if err1 != nil || err2 != nil || owner == uid {
			continue
		}
		if slices.Contains(ports, publishedPort{Protocol: protocol, Port: int(port)}) {
			return fmt.Errorf("%s already listens on port %d/%s; stop it or choose another port", portHolder(owner), port, protocol)
		}
	}
	return lines.Err()
}
