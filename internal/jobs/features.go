package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

type FeatureArgs struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// settingStacksToResume lists the IDs of the stacks that ran when Docker was switched off.
const settingStacksToResume = "docker_resume"

// ErrDatabasesLeft names no database: the message must not tell more than the person may see.
type ErrDatabasesLeft int

func (n ErrDatabasesLeft) Error() string {
	if n == 1 {
		return "There is still 1 database. Delete it first; a database of a site in the trash counts, too."
	}
	return fmt.Sprintf("There are still %d databases. Delete them first; those of sites in the trash count, too.", int(n))
}

// DatabasesGone returns ErrDatabasesLeft while the panel knows any database.
func DatabasesGone(ctx context.Context, q *db.Queries) error {
	rows, err := q.ListDatabases(ctx)
	if err == nil && len(rows) > 0 {
		return ErrDatabasesLeft(len(rows))
	}
	return err
}

// SwitchOff takes effect at once, without waiting for the queue. It is enough for features without processes of their own.
func SwitchOff(ctx context.Context, s *store.Store, name string) error {
	if err := features.Set(ctx, s, name, false); err != nil {
		return err
	}
	if name == diskFeature {
		return forgetDisks(ctx, s)
	}
	if name == errorsFeature {
		return forgetSiteErrors(ctx, s)
	}
	if name == codingFeature {
		return cancelAllReviews(ctx, s)
	}
	if name == DrivesFeature {
		return cancelAllDriveCopies(ctx, s)
	}
	if name != "agents" {
		return nil
	}
	return StopAllAgents(ctx, s, "AI agent access was switched off.")
}

func switchFeature(ctx context.Context, r *Run, a FeatureArgs) error {
	change := switchOff
	if a.Enabled {
		change = switchOn
	}
	if err := change(ctx, r, a.Name); err != nil {
		return err
	}
	return featuresChanged(ctx, r.Store)
}

func featuresChanged(ctx context.Context, s *store.Store) error {
	return events.Publish(ctx, s, events.Event{Type: "system", Data: map[string]any{"features": true}})
}

// switchOff marks a feature as off only after its processes have ended.
func switchOff(ctx context.Context, r *Run, name string) error {
	switch name {
	case "docker":
		if err := stopStacks(ctx, r); err != nil {
			return err
		}
	case "databases":
		return switchOffDatabases(ctx, r)
	case "cloud":
		if err := CloudUnused(ctx, r.Store.Queries); err != nil {
			return err
		}
	case "ssh": // the panel refuses all logins from here on; without keys, sshd does too
		if err := SwitchOff(context.WithoutCancel(ctx), r.Store, name); err != nil {
			return err
		}
		_, err := r.Agent.SiteShellKeys(ctx, ops.SiteShellKeysIn{Keys: []string{}})
		return err
	case codingFeature:
		if _, err := r.Agent.CodingStopAll(ctx, ops.CodingStopAllIn{}); err != nil {
			return err
		}
	case mailFeature:
		if err := switchOffMail(ctx, r); err != nil {
			return err
		}
	case quotaFeature:
		if err := switchOffQuota(ctx, r); err != nil {
			return err
		}
	case attackMapFeature:
		if err := forgetCountries(ctx, r); err != nil {
			return err
		}
	case vpnFeature:
		return switchOffVPN(ctx, r)
	}
	return SwitchOff(context.WithoutCancel(ctx), r.Store, name)
}

func switchOn(ctx context.Context, r *Run, name string) error {
	i := slices.IndexFunc(features.All, func(f features.Feature) bool { return f.Name == name })
	if i < 0 {
		return fmt.Errorf("there is no feature %q", name)
	}
	for _, c := range features.All[i].Needs {
		r.Printf("Installing %s", c)
		if _, err := r.Agent.ComponentInstall(ctx, ops.ComponentInstallIn{Component: c}); err != nil {
			return err
		}
	}
	if name == "databases" {
		if _, err := r.Agent.DBPower(ctx, ops.DBPowerIn{On: true}); err != nil {
			return fmt.Errorf("start the database servers: %w", err)
		}
	}
	if name == "ssh" {
		if err := syncShellKeys(ctx, r); err != nil {
			return err
		}
	}
	if name == mailFeature {
		if err := switchOnMail(ctx, r); err != nil {
			return err
		}
	}
	if name == vpnFeature {
		return switchOnVPN(ctx, r)
	}
	if name == quotaFeature {
		if err := switchOnQuota(ctx, r); err != nil {
			return err
		}
	}
	if err := features.Set(ctx, r.Store, name, true); err != nil {
		return err
	}
	if name == diskFeature {
		return startDiskCheck(ctx, r.Deps, diskCheckArgs{}, time.Time{})
	}
	if name == "docker" {
		return resumeStacks(ctx, r)
	}
	if name == attackMapFeature { // on already, so that the page can say what it waits for, and planCountries tries again after a failure
		return errors.Join(featuresChanged(ctx, r.Store), loadCountries(ctx, r))
	}
	return nil
}

func switchOffDatabases(ctx context.Context, r *Run) error {
	if err := DatabasesGone(ctx, r.Store.Queries); err != nil {
		return err
	}
	r.Printf("Stopping the database servers")
	if _, err := r.Agent.DBPower(ctx, ops.DBPowerIn{On: false}); err != nil {
		return fmt.Errorf("databases stay on: %w", err)
	}
	clean := context.WithoutCancel(ctx)
	err := r.Store.Tx(clean, func(q *db.Queries) error {
		if err := DatabasesGone(clean, q); err != nil { // somebody created one meanwhile
			return err
		}
		return features.SetIn(clean, q, "databases", false)
	})
	if err != nil {
		_, back := r.Agent.DBPower(clean, ops.DBPowerIn{On: true})
		return errors.Join(err, back)
	}
	return nil
}

// stopStacks shuts down every stack, also those that only have an idle Docker daemon. It goes on after a failure, so that one
// broken stack doesn't keep the others running.
func stopStacks(ctx context.Context, r *Run) error {
	stacks, err := r.Store.ListStacks(ctx)
	if err != nil {
		return err
	}
	var failed []string
	for _, s := range stacks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.Printf("Stopping stack %s", s.Name)
		if err := shutDownStack(ctx, r, s); err != nil {
			failed = append(failed, s.Name+": "+err.Error())
		}
	}
	if len(stacks) > 0 {
		stackRulesChanged(ctx, r)
	}
	if len(failed) > 0 {
		return fmt.Errorf("Docker stays on, because %d of %d stacks could not be stopped. The others are stopped now. %s", len(failed), len(stacks), strings.Join(failed, "; ")) //nolint:staticcheck // a name
	}
	return ctx.Err()
}

func shutDownStack(ctx context.Context, r *Run, stack db.Stack) error {
	ctx, scrub, err := stackSession(ctx, r, stack)
	if err != nil {
		return err
	}
	_, err = r.Agent.StackControl(ctx, ops.StackControlIn{Name: stack.Name, Action: "shutdown"})
	if err != nil && ops.ErrorCode(err) != "not_found" { // not found: never set up, so nothing runs
		return errors.New(scrub(err.Error()))
	}
	clean := context.WithoutCancel(ctx)
	if err := r.Store.EnableStackRules(clean, db.EnableStackRulesParams{Enabled: 0, StackID: &stack.ID}); err != nil {
		return err
	}
	if stack.State != StackActive {
		return nil
	}
	// Together, so that a switch-off that stops halfway still knows what ran.
	err = r.Store.Tx(clean, func(q *db.Queries) error {
		if err := changeResume(clean, q, func(ids []int64) []int64 { return append(ids, stack.ID) }); err != nil {
			return err
		}
		return q.SetStackState(clean, db.SetStackStateParams{State: StackStopped, ID: stack.ID})
	})
	if err != nil {
		return err
	}
	return errors.Join(appStackChanged(clean, r, stack.ID), publishStack(clean, r.Deps, stack.ID, StackStopped))
}

// resumeStacks starts the stacks that ran when Docker was switched off, and only those.
func resumeStacks(ctx context.Context, r *Run) error {
	ids, err := stacksToResume(ctx, r.Store.Queries)
	if err != nil {
		return err
	}
	var failed []string
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		stack, err := r.Store.GetStack(ctx, id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) { // no rows: deleted meanwhile
			return err
		}
		if err == nil && stack.State == StackStopped {
			if err := resumeStack(ctx, r, stack); err != nil {
				failed = append(failed, stack.Name+": "+err.Error())
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := forgetResume(ctx, r.Store, id); err != nil {
			return err
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("Docker is on, but %d stacks did not start. %s", len(failed), strings.Join(failed, "; ")) //nolint:staticcheck // a name
	}
	return nil
}

func resumeStack(ctx context.Context, r *Run, stack db.Stack) error {
	offline, err := appRests(ctx, r.Store.Queries, stack)
	if err != nil {
		return err
	}
	if offline { // followSite starts what is active
		r.Printf("The app %s starts when its site is back online", stack.Name)
		return SetStackState(ctx, r.Deps, stack.ID, StackActive, "")
	}
	r.Printf("Starting stack %s", stack.Name)
	return controlStack(ctx, r, StackControlArgs{StackID: stack.ID, Action: "start"})
}

func stacksToResume(ctx context.Context, q *db.Queries) (ids []int64, err error) {
	raw, err := q.GetSetting(ctx, settingStacksToResume)
	if errors.Is(err, sql.ErrNoRows) || err == nil && raw == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ids, json.Unmarshal([]byte(raw), &ids)
}

func changeResume(ctx context.Context, q *db.Queries, change func(ids []int64) []int64) error {
	ids, err := stacksToResume(ctx, q)
	if err != nil {
		return err
	}
	ids = change(ids)
	slices.Sort(ids)
	raw, err := json.Marshal(slices.Compact(ids))
	if err != nil {
		return err
	}
	return q.SetSetting(ctx, db.SetSettingParams{Key: settingStacksToResume, Value: string(raw)})
}

// forgetResume also runs when a person starts or stops the stack: what they chose counts more than what ran before.
func forgetResume(ctx context.Context, s *store.Store, id int64) error {
	return s.Tx(ctx, func(q *db.Queries) error {
		return changeResume(ctx, q, func(ids []int64) []int64 {
			return slices.DeleteFunc(ids, func(i int64) bool { return i == id })
		})
	})
}

func init() { Handle("feature.set", switchFeature) }
