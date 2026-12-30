package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
)

// A drive belongs to a person, see ADR 048. rclone reads it in a sealed unit that has the token and no site. Neither the log nor an error
// says what is in a drive, so what rclone writes stays in the unit, and driveProblem says what it means.

func init() {
	Helpers["drive"] = driveHelper
	Helpers["drive-receive"] = driveReceiveHelper
	fileOps[opDropPart] = fileOp(siteops.DropPart)
	fileOps[opDriveFolder] = fileOp(siteops.ArrivingFolder)
}

const (
	opDropPart    = "drive-drop"
	opDriveFolder = "drive-mkdir"

	maxDriveEntries = 5000
	maxDriveReply   = 900 << 10 // of proto.MaxFrame, which the token needs a part of
)

type driveJob struct {
	Action   string // list or fetch
	Kind     string // gdrive or onedrive
	Account  ops.CloudAccount
	Path     string
	MaxBytes int64
}

func (j driveJob) options() ([][2]string, error) {
	return checkedOptions(cloudValues(j.Kind, j.Account, driveRights))
}

func (j driveJob) unit() (sealedUnit, error) {
	if _, err := j.options(); err != nil {
		return sealedUnit{}, proto.Errorf("failed", "%v", err)
	}
	return sealedUnit{helper: "drive", job: j, rclone: true, cloudOnly: true, secrets: storageSecrets(nil, []ops.CloudAccount{j.Account})}, nil
}

// driveGate bounds how many units for drives run at once, and how many callers wait, because each holds a connection of the agent.
type driveGate struct{ places, callers chan struct{} }

func newDriveGate(places, callers int) driveGate {
	return driveGate{make(chan struct{}, places), make(chan struct{}, callers)}
}

var (
	driveLists = newDriveGate(4, 16)
	// Fewer than longPlaces: a slow drive must not keep other sites from packing or copying.
	driveCopies = newDriveGate(2, 16)
)

func (g driveGate) enter(ctx context.Context) (leave func(), err error) {
	select {
	case g.callers <- struct{}{}:
	default:
		return nil, proto.Errorf("busy", "too many drives are in use right now; try again later")
	}
	select {
	case g.places <- struct{}{}:
		return func() { <-g.places; <-g.callers }, nil
	case <-ctx.Done():
		<-g.callers
		return nil, fmt.Errorf("wait for other drives: %w", ctx.Err())
	}
}

func (a *Agent) DriveList(ctx context.Context, in ops.DriveListIn) (out ops.DriveListOut, err error) {
	unit, err := driveJob{Action: "list", Kind: in.Kind, Account: in.Account, Path: in.Path}.unit()
	if err != nil {
		return out, err
	}
	leave, err := driveLists.enter(ctx)
	if err != nil {
		return out, err
	}
	defer leave()
	var r proto.Response
	if err := unit.ask(ctx, &r); err != nil {
		return out, err
	}
	if r.Error != nil {
		return out, r.Error
	}
	return out, json.Unmarshal(r.Output, &out)
}

func driveHelper([]string) error {
	if err := checkSealed(); err != nil {
		return err
	}
	var j driveJob
	if err := json.NewDecoder(os.Stdin).Decode(&j); err != nil {
		return err
	}
	ctx, stop := helperContext()
	defer stop()
	options, err := j.options()
	if err != nil {
		return err
	}
	if err := writeRcloneConfig(options); err != nil {
		return err
	}
	token := func() string { return changedToken([]ops.CloudAccount{j.Account}) }
	switch j.Action {
	case "list":
		out, err := j.list(ctx, driveRclone)
		out.Token = token()
		return answer(out, err)
	case "fetch":
		return j.fetch(ctx, driveRclone, token, os.Stdout)
	}
	return errors.New("unknown action")
}

// drivePlace is a folder of the drive, "." for its root, or with a leaf one file in it.
type drivePlace struct{ folder, leaf string }

// rcloneRun is driveRclone, or its stand-in in a test.
type rcloneRun func(ctx context.Context, stdout io.Writer, at drivePlace, command string, args ...string) error

const (
	placeName = "item"
	leafFile  = rcloneFolder + "/leaf"
)

func driveRclone(ctx context.Context, stdout io.Writer, at drivePlace, command string, args ...string) error {
	if err := os.WriteFile(leafFile, []byte(at.leaf+"\n"), 0o600); err != nil { //nolint:forbidigo // a file system of this unit only, see checkSealed
		return err
	}
	c := at.command(command, args...)
	c.Stdout = stdout
	_, err := exec.Run(ctx, c)
	return err
}

// command keeps the path out of the arguments, which every user of the server can read. An alias in the environment takes a folder with any
// sign in its name, but no file. So rclone lists the folder and takes only what has exactly the name of the leaf. If there is no such file, that
// is no error: it finds nothing.
func (at drivePlace) command(command string, args ...string) exec.Cmd {
	all := append([]string{
		command, "--config", rcloneConfig, "--cache-dir", rcloneFolder + "/cache", "--transfers", "1", "--checkers", "2", "--buffer-size", "4M",
		"--stats", "0", "--contimeout", "20s", "--timeout", "2m",
		"--retries", "1", // a second try would send a file again from its start
	}, args...)
	if at.leaf != "" {
		all = append(all, "--files-from-raw", leafFile)
	}
	folder := at.folder
	if folder == "." {
		folder = ""
	}
	variable := "RCLONE_CONFIG_" + strings.ToUpper(placeName)
	return exec.Cmd{
		Bin: exec.Rclone, Args: append(all, "--", placeName+":"),
		Env: []string{variable + "_TYPE=alias", variable + "_REMOTE=" + remoteName + ":" + folder},
	}
}

func (j driveJob) file() drivePlace { return drivePlace{path.Dir(j.Path), path.Base(j.Path)} }

// driveItem is an entry of "rclone lsjson".
type driveItem struct {
	Name    string
	Size    int64
	ModTime string
	IsDir   bool
	Hashes  map[string]string
}

func (j driveJob) folder(ctx context.Context, rclone rcloneRun, name string) (found []driveItem, err error) {
	var list helperAnswer
	err = rclone(ctx, &list, drivePlace{folder: name}, "lsjson", "--no-mimetype")
	if list.full {
		return nil, proto.Errorf("failed", "this folder of the drive has too many files to be read")
	}
	if err != nil {
		return nil, driveProblem(err, name)
	}
	if json.Unmarshal(list.Bytes(), &found) != nil { // its error could quote a name
		return nil, errors.New("the list of the drive can't be read")
	}
	return found, nil
}

func (j driveJob) list(ctx context.Context, rclone rcloneRun) (out ops.DriveListOut, err error) {
	found, err := j.folder(ctx, rclone, j.Path)
	if err != nil {
		return out, err
	}
	return j.entries(found), nil
}

func (j driveJob) entries(found []driveItem) (out ops.DriveListOut) {
	out.Entries = []ops.DriveEntry{}
	found = slices.DeleteFunc(found, func(f driveItem) bool { return !usableName(j.Path, f.Name) })
	count := j.countNames(found)
	for _, n := range count {
		if n > 1 {
			out.Twice++
		}
	}
	found = slices.DeleteFunc(found, func(f driveItem) bool { return count[j.sameName(f.Name)] > 1 })
	slices.SortFunc(found, func(a, b driveItem) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
	})
	size := 0
	for _, f := range found {
		entry := f.entry()
		line, _ := json.Marshal(entry)
		if size += len(line) + 1; size > maxDriveReply || len(out.Entries) == maxDriveEntries {
			out.Truncated = true
			break
		}
		out.Entries = append(out.Entries, entry)
	}
	return out
}

func (f driveItem) entry() ops.DriveEntry {
	e := ops.DriveEntry{Name: f.Name, Dir: f.IsDir}
	if !f.IsDir { // the size of a folder differs by service and means nothing here
		e.Size = max(f.Size, -1)
	}
	if t, err := time.Parse(time.RFC3339, f.ModTime); err == nil {
		e.Modified = t.Unix()
	}
	return e
}

// usableName is false for names that could not be sent back as a path.
func usableName(folder, name string) bool {
	return name != "." && !strings.Contains(name, "/") && validate.FilePath(name) == nil && validate.FilePath(path.Join(folder, name)) == nil
}

// sameName: names that OneDrive takes for one have one form.
func (j driveJob) sameName(name string) string {
	if j.Kind == "onedrive" {
		return strings.ToLower(name)
	}
	return name
}

func (j driveJob) countNames(found []driveItem) map[string]int {
	count := map[string]int{}
	for _, f := range found {
		count[j.sameName(f.Name)]++
	}
	return count
}

// driveEnd closes the stream of a fetch. Without it the file isn't complete.
type driveEnd struct {
	Token string       `json:"token,omitempty"`
	Error *proto.Error `json:"error,omitempty"`
}

// fetch writes a head with siteops.FileFacts, the content in data frames, and the end.
func (j driveJob) fetch(ctx context.Context, rclone rcloneRun, token func() string, to io.Writer) error {
	err := j.send(ctx, rclone, to)
	end := driveEnd{Token: token()}
	if err != nil {
		end = driveEnd{Error: helperError(err)}
	}
	return writeJSONFrame(to, siteops.FrameEnd, end)
}

func writeJSONFrame(to io.Writer, kind byte, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return siteops.WriteFrame(to, kind, body)
}

func (j driveJob) send(ctx context.Context, rclone rcloneRun, to io.Writer) error {
	facts, err := j.facts(ctx, rclone)
	if err != nil {
		return err
	}
	if err := writeJSONFrame(to, siteops.FrameHead, facts); err != nil {
		return err
	}
	content := &countingWriter{to: siteops.DataWriter{To: to}}
	if err := rclone(ctx, content, j.file(), "cat"); err != nil {
		return driveProblem(err, j.Path)
	}
	if facts.Size < 0 && content.size == 0 { // rclone says nothing if the file is gone since the look at it
		return errNotInDrive
	}
	return nil
}

type countingWriter struct {
	to   io.Writer
	size int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.to.Write(p)
	c.size += int64(n)
	return n, err
}

func (j driveJob) facts(ctx context.Context, rclone rcloneRun) (facts siteops.FileFacts, err error) {
	var stat helperAnswer
	if err := rclone(ctx, &stat, j.file(), "lsjson", "--no-mimetype", "--hash"); err != nil {
		return facts, driveProblem(err, j.Path)
	}
	var found []driveItem
	if json.Unmarshal(stat.Bytes(), &found) != nil {
		return facts, errors.New("the answer of the drive can't be read")
	}
	if len(found) == 0 {
		return facts, errNotInDrive
	}
	if len(found) > 1 { // "rclone cat" would send them all, one after the other
		return facts, errTwiceInDrive
	}
	item := found[0]
	switch {
	case item.IsDir:
		return facts, proto.Errorf("invalid", "this is a folder of the drive, not a file")
	case item.Size > j.MaxBytes:
		return facts, siteops.TooLarge(j.MaxBytes)
	case item.Size < 0:
		return siteops.FileFacts{Size: -1}, nil
	}
	facts.Size = item.Size
	for _, kind := range siteops.Checksums {
		if item.Hashes[kind] != "" {
			facts.Hash, facts.Sum = kind, item.Hashes[kind]
			break
		}
	}
	return facts, nil
}

var (
	errNotInDrive   = proto.Errorf("not_found", "this file or folder is no longer in the drive")
	errTwiceInDrive = proto.Errorf("conflict", "the drive has more than one file with this name; rename one there")
)

var (
	driveProblems = []struct {
		sign       *lazyre.Regexp
		code, text string
	}{
		{lazyre.New(`\bcannotDownloadAbusiveFile\b`), "denied", "Google takes this file for malware or spam, so it isn't copied"},
		{lazyre.New(`\b(accessNotConfigured|SERVICE_DISABLED)\b`), "failed", "the Google Drive API is switched off in the project of the app; switch it on in the Google Cloud console"},
		{lazyre.New(`\bexportSizeLimitExceeded\b`), "invalid", "Google doesn't export a document of this size"},
		{lazyre.New(`\b([a-z]*[rR]ateLimitExceeded|dailyLimitExceeded|downloadQuotaExceeded|activityLimitReached|tooManyRequests)\b`), "failed", "the drive takes no more requests for now; try again later"},
		{lazyre.New(`\b(insufficient\w*Permissions|ACCESS_TOKEN_SCOPE_INSUFFICIENT|accessDenied|cannotDownloadFile|forbidden to download)\b`), "denied", "the drive doesn't allow the panel to read this"},
		{lazyre.New(`\b(dial tcp|no such host|i/o timeout|connection refused|connection reset|TLS handshake)\b`), "failed", "the drive can't be reached"},
	}
	driveStatus = lazyre.New(`(?i)\berror (\d{3})\b`)
)

// driveProblem says what the output of rclone means without repeating it.
func driveProblem(err error, name string) error {
	var failed *exec.Error
	if !errors.As(err, &failed) {
		return err
	}
	if failed.Code == 3 || failed.Code == 4 {
		return errNotInDrive
	}
	if signInRefused(failed.Output) && !signInRefused(name) { // rclone repeats the name
		return proto.Errorf("sign_in", "the drive no longer accepts the sign-in; connect it again")
	}
	for _, p := range driveProblems {
		if p.sign.MatchString(failed.Output) {
			return proto.Errorf(p.code, "%s", p.text)
		}
	}
	if m := driveStatus.FindStringSubmatch(failed.Output); m != nil {
		return proto.Errorf("failed", "the drive answered with the error %s", m[1])
	}
	return proto.Errorf("failed", "the drive can't be read; rclone ended with the code %d", failed.Code)
}

// driveReceiveHelper runs as the user of the site or workspace.
func driveReceiveHelper(args []string) error {
	return copyHelper(args, 1, func(ctx context.Context, root *os.Root, _ []string) error {
		return answer(siteops.Receive(ctx, root, os.Stdin))
	})
}

func (a *Agent) DriveFetch(ctx context.Context, in ops.DriveFetchIn) (out ops.DriveFetchOut, err error) {
	if in.Path == "." || in.Target == "." {
		return out, proto.Errorf("invalid", "not a file name")
	}
	username, err := siteUserOf(in.Place)
	if err != nil {
		return out, err
	}
	unit, err := driveJob{Action: "fetch", Kind: in.Kind, Account: in.Account, Path: in.Path, MaxBytes: in.MaxBytes}.unit()
	if err != nil {
		return out, err
	}
	free, err := driveTurn(ctx, a, in.Place)
	if err != nil {
		return out, err
	}
	defer free()
	silent := false
	receive := func(ctx context.Context, stdin *os.File) error {
		reply := &limitedBuffer{max: proto.MaxFrame}
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"drive-receive", in.Place}, User: username, Stdin: stdin, Stdout: reply})
		if text := bytes.TrimSpace(reply.Bytes()); len(text) > 0 { // it knows best whether the file is there, also when ctx ended meanwhile
			return readAnswer(text, &struct{}{})
		}
		silent = true
		return cmp.Or(helperCrash(err), errors.New("the helper process gave no answer"))
	}
	c := driveCopy{
		in: in, room: func() error { return driveRoom(siteops.AppDir(in.Place)) },
		news: func(format string, args ...any) { progress(ctx, format, args...) },
	}
	if err := c.run(ctx, unit.run, receive); err != nil {
		if silent { // killed, so the unfinished file can be left
			err = errors.Join(err, cleanUp(ctx, in.Place, opDropPart, siteops.DropPartIn{Path: in.Target}))
		}
		return out, err
	}
	a.fileChanged(ctx, in.Place)
	return ops.DriveFetchOut{Size: c.size, Token: c.token}, nil
}

func (a *Agent) DriveMkdir(ctx context.Context, in ops.DriveMkdirIn) (ops.DriveMkdirOut, error) {
	defer a.fileChanged(ctx, in.Place)
	return asSite[ops.DriveMkdirOut](ctx, in.Place, opDriveFolder, ops.FileMkdirIn{Site: in.Place, Path: in.Path})
}

func (a *Agent) DriveDrop(ctx context.Context, in ops.DriveDropIn) (ops.DriveDropOut, error) {
	defer a.fileChanged(ctx, in.Place)
	return asSite[ops.DriveDropOut](ctx, in.Place, opDropPart, siteops.DropPartIn{Path: in.Target})
}

// driveTurn: a second copy to the same place waits first of all, so that it holds nothing that others need.
func driveTurn(ctx context.Context, a *Agent, place string) (free func(), err error) {
	unlock, err := a.locks.lock(ctx, "drive.fetch:"+place)
	if err != nil {
		return nil, err
	}
	leave, err := driveCopies.enter(ctx)
	if err != nil {
		unlock()
		return nil, err
	}
	release, err := helperQueue.take(ctx, true, place)
	if err != nil {
		leave()
		unlock()
		return nil, err
	}
	return func() { release(); leave(); unlock() }, nil
}

func driveRoom(folder string) error {
	free, err := space(folder)
	if err != nil {
		return err
	}
	if free < diskReserve {
		return proto.Errorf("failed", "the disk is almost full, so the file was not copied")
	}
	return nil
}
