package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/api"
	"bulwarkcp/internal/sshlogin"
)

// serveSSH is optional: the panel also works on a server where the account for it can't exist.
func serveSSH(ctx context.Context, s *api.Server) {
	l, uid, err := sshListener()
	if err != nil {
		s.Log.Warn("SSH for sites is not available", "error", err)
		return
	}
	s.ServeSSH(ctx, l, func(conn *net.UnixConn) bool { return peerIs(conn, uid) })
}

func sshListener() (*net.UnixListener, uint32, error) {
	account, err := sshlogin.LookupAccount()
	if err != nil {
		return nil, 0, err
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		return nil, 0, err
	}
	l, err := openTo(sshlogin.Socket, uint32(uid))
	return l, uint32(uid), err
}

// openTo opens a socket that only this program and one other user may connect to. The panel isn't in the group of that user, so
// an access list names it.
func openTo(socket string, uid uint32) (*net.UnixListener, error) {
	_ = os.Remove(socket)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := errors.Join(os.Chmod(socket, 0o600), unix.Setxattr(socket, "system.posix_acl_access", accessFor(uid), 0)); err != nil {
		return nil, errors.Join(fmt.Errorf("limit %s to its user: %w", socket, err), l.Close())
	}
	return l, nil
}

// accessFor is the access list "u::rw-,u:<uid>:rw-,g::---,m::rw-,o::---" as the kernel reads it, see linux/posix_acl_xattr.h.
func accessFor(uid uint32) []byte {
	const (
		version                       = 2
		owner, user, group, mask, all = 0x01, 0x02, 0x04, 0x10, 0x20
		readWrite, nobody             = 6, 0xffffffff
	)
	list := binary.LittleEndian.AppendUint32(nil, version)
	for _, entry := range []struct {
		tag, rights uint16
		id          uint32
	}{{owner, readWrite, nobody}, {user, readWrite, uid}, {group, 0, nobody}, {mask, readWrite, nobody}, {all, 0, nobody}} {
		list = binary.LittleEndian.AppendUint16(list, entry.tag)
		list = binary.LittleEndian.AppendUint16(list, entry.rights)
		list = binary.LittleEndian.AppendUint32(list, entry.id)
	}
	return list
}

// peerIs asks the kernel which user connected.
func peerIs(conn *net.UnixConn, uid uint32) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var peer *unix.Ucred
	var failed error
	err = raw.Control(func(fd uintptr) { peer, failed = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	return err == nil && failed == nil && peer.Uid == uid
}
