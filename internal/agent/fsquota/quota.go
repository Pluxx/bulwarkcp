package fsquota

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

// Modes say who made the limits possible, and so what may be switched off again.
const (
	Own    = "own"    // a quota file of the panel, on ext4
	Hidden = "hidden" // the file system counts all the time, the panel only has it enforce the limits
	Given  = "given"  // the owner of the server had quotas before
)

// fileName is not the usual one, so that no other tool takes it for its own. ext4 wants it at the top of the file system.
const fileName = "aquota.bulwarkcp"

type Site struct {
	Name    string   `json:"name"`
	UID     int      `json:"uid"`
	Folders []string `json:"folders"`
}

// Problem says why there can be no limits, or "". Switching on can still fail.
func (m Mount) Problem() (string, error) {
	flags, err := m.state()
	switch {
	case err != nil:
		return "", err
	case flags&counts != 0:
		return "", nil
	case m.Type == "xfs":
		return ProblemRestart, nil
	case m.Type != "ext4" || !m.whole:
		return ProblemFilesystem, nil
	case m.hasOption("usrquota") || m.hasOption("usrjquota=") && !m.hasOption("usrjquota="+fileName):
		return ProblemPackage, nil // quotas are planned in /etc/fstab, but nothing has switched them on
	case !hasModule():
		return ProblemKernel, nil
	}
	if _, err := os.Stat("/dev/block/" + m.Device); err != nil {
		return ProblemFilesystem, nil //nolint:nilerr // a container
	}
	return "", nil
}

func (m Mount) Active() (bool, error) {
	flags, err := m.state()
	return flags&enforces != 0, err
}

// On has the file system enforce limits, and undoes everything if that fails. was is the mode of an earlier call, or "".
func (m Mount) On(was string, sites []Site) (mode string, err error) {
	flags, err := m.state()
	if err != nil {
		return "", err
	}
	if flags&enforces != 0 {
		if was != "" {
			return was, nil
		}
		if !m.hasOption("usrjquota=" + fileName) {
			return Given, nil
		}
		if err := m.Off(Own); err != nil { // an earlier start was interrupted, and its count may be wrong
			return "", fmt.Errorf("start over: %w", err)
		}
		flags = 0
	}
	if flags&counts != 0 {
		if err := m.enforce(true); err != nil {
			return "", fmt.Errorf("switch on the limits of %s: %w", m.Point, err)
		}
		return Hidden, nil
	}
	if problem, err := m.Problem(); err != nil || problem != "" {
		return "", errors.Join(err, fmt.Errorf("%s can't have limits: %s", m.Point, problem))
	}
	if err := m.makeFile(); err != nil {
		return "", fmt.Errorf("create the file for the limits: %w", err)
	}
	if err = m.startFile(); err == nil {
		err = m.countAll(sites)
	}
	if err != nil {
		return "", errors.Join(err, m.Off(Own))
	}
	return Own, nil
}

// Start is for each boot.
func (m Mount) Start(mode string) error {
	active, err := m.Active()
	if err != nil || active || mode == Given {
		return err
	}
	if mode == Hidden {
		return m.enforce(true)
	}
	return m.startFile()
}

func (m Mount) startFile() error {
	if err := m.configure([2]string{"usrjquota", fileName}, [2]string{"jqfmt", "vfsv1"}); err != nil {
		return err
	}
	if err := m.onDevice(quotaOn, formatV1, m.file()); err != nil {
		return fmt.Errorf("switch on the limits of %s: %w", m.Point, err)
	}
	return nil
}

// Off keeps all files of the sites, and quotas that were there before the panel.
func (m Mount) Off(mode string) error {
	if mode == Given || mode == "" {
		return nil
	}
	flags, err := m.state()
	if err != nil {
		return err
	}
	if mode == Hidden {
		if flags&enforces == 0 {
			return nil
		}
		return m.enforce(false)
	}
	if flags != 0 {
		if err := m.onDevice(quotaOff, 0, m.file()); err != nil {
			return fmt.Errorf("switch off the limits of %s: %w", m.Point, err)
		}
	}
	configured := m.configure([2]string{"usrjquota", ""})
	root, err := os.OpenRoot(m.Point)
	if err != nil {
		return errors.Join(configured, err)
	}
	defer root.Close()
	return errors.Join(configured, removeFile(root, fileName)) // nothing uses the file any more
}

func (m Mount) file() string {
	if m.Point == "/" {
		return "/" + fileName
	}
	return m.Point + "/" + fileName
}

// makeFile writes what "quotacheck" would for a file system without files: a header, the settings and the empty root of a tree.
func (m Mount) makeFile() error {
	root, err := os.OpenRoot(m.Point)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := removeFile(root, fileName); err != nil {
		return err
	}
	f, err := root.OpenFile(fileName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(emptyFile())
	return errors.Join(err, f.Sync(), f.Close())
}

func emptyFile() []byte {
	const magic, version, week, blocks = 0xd9c01f11, 1, 7 * 24 * 60 * 60, 2
	out := make([]byte, blocks*block)
	for i, v := range []uint32{magic, version, week, week, 0, blocks, 0, 0} {
		binary.LittleEndian.PutUint32(out[4*i:], v)
	}
	return out
}
