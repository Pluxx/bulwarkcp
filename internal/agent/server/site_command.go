package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/sshlogin"
)

// SiteCommand hands three connections of the panel to a command as its input, output and errors. The agent never sees the command.
func (a *Agent) SiteCommand(ctx context.Context, in ops.SiteCommandIn) (out ops.SiteCommandOut, err error) {
	if err := a.mayRunCommand(ctx, in.Name); err != nil {
		return out, err
	}
	streams, err := commandStreams(sshlogin.CommandSocket(in.Socket))
	if err != nil {
		return out, err
	}
	defer closeAll(streams)
	props := append(siteops.Sandbox(in.Name), siteops.EnvironmentFile(in.Name), "BindsTo=bulwarkcp-api.service", "RuntimeMaxSec=1h")
	_, err = exec.Host(ctx, exec.Cmd{
		Bin: exec.SiteShell, Args: []string{in.Name, siteops.PHPBinary(lastPHPVersion(in.Name)), siteops.SearchPath(), "command"},
		Stdin: streams[0], Stdout: streams[1], Stderr: streams[2],
	}, props...)
	if exit, ok := errors.AsType[*exec.Error](err); ok && exit.Code > 0 && ctx.Err() == nil {
		out.Code, err = exit.Code, nil
	}
	return out, err
}

func (a *Agent) mayRunCommand(ctx context.Context, site string) error {
	if _, err := siteUserOf(site); err != nil {
		return err
	}
	unlock, err := a.locks.lock(ctx, "site:"+site)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := readSite(site); err != nil { // one in the trash has a user, too
		return err
	}
	return notSuspended(site)
}

// commandStreams connects once for each stream and says which one it is. They block, because programs expect that.
func commandStreams(socket string) (streams []*os.File, err error) {
	panel, err := user.Lookup(panelUser)
	if err != nil {
		return nil, err
	}
	for number := range byte(3) {
		stream, err := connectTo(socket, panel.Uid)
		if err == nil {
			streams = append(streams, stream)
			_, err = stream.Write([]byte{number})
		}
		if err != nil {
			closeAll(streams)
			return nil, err
		}
	}
	return streams, nil
}

// connectTo makes sure that the panel itself listens there: a site gets this connection, which root made.
func connectTo(socket, uid string) (*os.File, error) {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "stream")
	if err := unix.Connect(fd, &unix.SockaddrUnix{Name: socket}); err != nil {
		return nil, errors.Join(proto.Errorf("not_found", "the panel doesn't wait for this command"), f.Close())
	}
	peer, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("look at the socket: %w", err), f.Close())
	}
	if strconv.FormatUint(uint64(peer.Uid), 10) != uid {
		return nil, errors.Join(proto.Errorf("denied", "this socket is not one of the panel"), f.Close())
	}
	return f, nil
}

func closeAll(files []*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}
