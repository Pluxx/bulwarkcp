package jobs

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/cloudauth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	DrivesFeature = "drives"

	driveUnused   = 90 * 24 * time.Hour
	revokeTimeout = 10 * time.Second
)

// driveCloud is replaced in tests.
var driveCloud cloudauth.Client

// DriveLabel seals an account to its person and name, so it can't move to another row.
func DriveLabel(userID int64, name string) string { return fmt.Sprintf("drives:%d:%s", userID, name) }

func OpenDrive(box *secrets.Box, d db.Drife) (account ops.CloudAccount, err error) {
	err = box.OpenJSON(DriveLabel(d.UserID, d.Name), d.AccountEnc, &account)
	return account, err
}

// AllDrives returns the drives of everybody, for checks that concern the server. Never show them.
func AllDrives(ctx context.Context, q *db.Queries) ([]db.Drife, error) {
	return q.ListIdleDrives(ctx, math.MaxInt64)
}

// SettleDrive runs after each operation on a drive: it keeps a token that changed and notes a sign-in that ended. Both only over
// what was read, because a new sign-in in the meantime counts more.
func SettleDrive(ctx context.Context, d *Deps, drive db.Drife, account ops.CloudAccount, token string, failure error) error {
	ctx = context.WithoutCancel(ctx)
	if ops.ErrorCode(failure) == "sign_in" {
		_, err := d.Store.SetDriveSignedOut(ctx, db.SetDriveSignedOutParams{ID: drive.ID, Old: drive.AccountEnc})
		return errors.Join(failure, err)
	}
	if failure != nil || token == "" && drive.SignedOut == 0 {
		return failure
	}
	if token != "" {
		account.Token = token
	}
	sealed, err := d.Box.SealJSON(DriveLabel(drive.UserID, drive.Name), account)
	if err != nil {
		return err
	}
	if _, err := d.Store.SetDriveToken(ctx, db.SetDriveTokenParams{AccountEnc: sealed, ID: drive.ID, Old: drive.AccountEnc}); err != nil {
		return fmt.Errorf("store the new token: %w", err)
	}
	return nil
}

// DisconnectDrive forgets the token first, then ends it at Google if it can. Only the first part may fail the call.
func DisconnectDrive(ctx context.Context, d *Deps, drive db.Drife, client cloudauth.Client, revoke bool) error {
	if _, err := d.Store.DeleteDrive(ctx, drive.ID); err != nil {
		return err
	}
	if !revoke {
		return nil
	}
	RevokeDrives(ctx, d, []db.Drife{drive}, client)
	return nil
}

// RevokeDrives ends the access of drives that are deleted already, as far as that works within a few seconds.
func RevokeDrives(ctx context.Context, d *Deps, drives []db.Drife, client cloudauth.Client) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
	defer cancel()
	for _, drive := range drives {
		if err := revokeDrive(ctx, d, drive, client); err != nil {
			d.Log.Warn("a disconnected drive could not be revoked at Google", "drive", drive.ID, "error", err)
		}
	}
}

// revokeDrive leaves the access alone while another drive uses the same account and project, which revoking would cut off too.
func revokeDrive(ctx context.Context, d *Deps, drive db.Drife, client cloudauth.Client) error {
	if drive.Kind != cloudauth.Google {
		return nil
	}
	account, err := OpenDrive(d.Box, drive)
	if err != nil {
		return err
	}
	others, err := AllDrives(ctx, d.Store.Queries)
	if err != nil {
		return err
	}
	shared := slices.ContainsFunc(others, func(o db.Drife) bool {
		other, err := OpenDrive(d.Box, o)
		return err == nil && o.Kind == drive.Kind && other.Drive == account.Drive && GoogleProject(other.ClientID) == GoogleProject(account.ClientID)
	})
	if shared {
		return nil
	}
	return client.Revoke(ctx, drive.Kind, account.Token)
}

// dropIdleDrives revokes nothing while the feature is off, which promises that no request is made.
func dropIdleDrives(ctx context.Context, d *Deps, now time.Time) error {
	idle, err := d.Store.ListIdleDrives(ctx, now.Add(-driveUnused).Unix())
	if err != nil {
		return err
	}
	on := features.Enabled(ctx, d.Store, DrivesFeature)
	for _, drive := range idle {
		if err := DisconnectDrive(ctx, d, drive, driveCloud, on); err != nil {
			return err
		}
		if err := d.Store.AddAudit(ctx, db.AddAuditParams{At: now.Unix(), ActorType: "system", Actor: "system", Action: "disconnect-idle-drive", Detail: fmt.Sprintf(`{"kind":%q}`, drive.Kind), Ok: 1}); err != nil {
			return err
		}
	}
	return nil
}

// CancelDriveCopies ends the waiting and running copies that match and returns them. Announce them after the commit.
func CancelDriveCopies(ctx context.Context, q *db.Queries, match func(db.Job) bool) (ids []int64, err error) {
	list, err := q.OpenDriveCopyJobs(ctx)
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(j db.Job) bool { return !match(j) })
	for _, j := range list {
		ids = append(ids, j.ID)
	}
	return ids, cancelAll(ctx, q, list)
}

// CopiesOf matches the copies that a person started.
func CopiesOf(userID int64) func(db.Job) bool {
	return func(j db.Job) bool { return j.UserID != nil && *j.UserID == userID }
}

// CopiesFrom matches the copies out of a drive. Arguments that can't be read count, too.
func CopiesFrom(box *secrets.Box, driveID int64) func(db.Job) bool {
	return func(j db.Job) bool {
		var a DriveCopyArgs
		return box.OpenJSON(argsLabel, j.ArgsEnc, &a) != nil || a.DriveID == driveID
	}
}

// cancelAllDriveCopies makes switching the feature off take effect at once.
func cancelAllDriveCopies(ctx context.Context, s *store.Store) error {
	err := s.Tx(ctx, func(q *db.Queries) error {
		_, err := CancelDriveCopies(ctx, q, func(db.Job) bool { return true })
		return err
	})
	Wake()
	return err
}

// GoogleProject is the number at the start of a client ID.
func GoogleProject(clientID string) string {
	number, _, _ := strings.Cut(clientID, "-")
	return number
}

// steering are names that a site could run, or that change how it runs, beyond those in runnable.
var steering = regexp.MustCompile(`(?i)\.(?:php[^.]*|phtml|phar)$|^\.(?:htaccess|user\.ini)$|^\.env`)

// agentFiles are what coding agents take instructions from.
var agentFiles = regexp.MustCompile(`(?i)^(?:AGENTS|CLAUDE|GEMINI)(?:\..*)?\.md$|^opencode\.jsonc?$`)

// DriveRuns looks at the name in the drive and at the one it would get here.
func DriveRuns(name string) bool {
	return eitherName(name, func(n string) bool { return runnable.MatchString(n) || steering.MatchString(n) })
}

// DriveSteersAgents matters in workspaces only.
func DriveSteersAgents(name string) bool { return eitherName(name, agentFiles.MatchString) }

func eitherName(name string, matches func(string) bool) bool {
	return matches(name) || matches(cleanName(name))
}

// DriveNameHere is the name that a file or folder gets if everything is allowed, or "".
func DriveNameHere(name string) string { return driveName(name, true) }

// driveName is the name an entry of a drive gets here, or "". A file such as .htaccess keeps its dot only after the yes to files
// that steer a site.
func driveName(name string, code bool) string {
	clean := cleanName(name)
	if code && name == "."+clean && steering.MatchString(name) && validate.FileName(name) == nil {
		return name
	}
	return clean
}
