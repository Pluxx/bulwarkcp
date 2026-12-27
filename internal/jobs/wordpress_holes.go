package jobs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/advisories"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/wordfence"
)

const (
	// SettingWordPressHoles is "1" while the panel looks once a day for known holes in WordPress, its plugins and themes.
	SettingWordPressHoles = "wordpress_holes"

	settingWordfenceKey   = "wordpress_holes_key"
	settingWordfenceTried = "wordpress_holes_tried" // Unix time
	settingWordfenceWait  = "wordpress_holes_wait"  // Unix time, before which Wordfence doesn't want to be asked
	settingWordfenceLast  = "wordpress_holes_last"
	settingWordfenceNotes = "wordpress_holes_notices" // JSON; whoever shows the holes has to show them
	wordPressHoles        = "security.wordpress_holes"
	wordPressHolesPrefix  = "wordpress-holes:"
	wordfenceKeyAlert     = wordPressHolesPrefix + "key"
)

// wordfenceAPI is a variable for the tests.
var wordfenceAPI wordfence.Client

// lastWordfence is the last look that worked.
type lastWordfence struct {
	At        int64          `json:"at"`
	Seen      wordfence.Seen `json:"seen"`
	Installed string         `json:"installed"` // checksum of all that was compared
}

func WordPressHolesSpec() Spec {
	return Spec{Kind: wordPressHoles, Title: "Look for known holes in WordPress", Lock: "wordpress-holes", Args: struct{}{}}
}

// WordfenceKey returns "" when there is none.
func WordfenceKey(ctx context.Context, d *Deps) (string, error) {
	text, err := d.Store.Setting(ctx, settingWordfenceKey)
	if err != nil || text == "" {
		return "", err
	}
	sealed, err := base64.RawStdEncoding.DecodeString(text)
	if err != nil {
		return "", errors.New("the stored key of Wordfence is damaged. Enter it again")
	}
	key, err := d.Box.Open(settingWordfenceKey, sealed)
	if err != nil {
		return "", errors.New("the stored key of Wordfence is damaged. Enter it again")
	}
	return string(key), nil
}

// SetWordfenceKey removes the key when it is empty.
func SetWordfenceKey(ctx context.Context, d *Deps, key string) error {
	value := ""
	if key != "" {
		value = base64.RawStdEncoding.EncodeToString(d.Box.Seal(settingWordfenceKey, []byte(key)))
	}
	return errors.Join(setSetting(ctx, d, settingWordfenceKey, value), ClearAlert(ctx, d, wordfenceKeyAlert))
}

// HasWordfenceKey doesn't open it.
func HasWordfenceKey(ctx context.Context, d *Deps) (bool, error) {
	text, err := d.Store.Setting(ctx, settingWordfenceKey)
	return text != "", err
}

// WordPressHolesChecked is the time of the last look that worked, 0 if there was none.
func WordPressHolesChecked(ctx context.Context, d *Deps) (int64, error) {
	last, err := loadLastWordfence(ctx, d)
	return last.At, err
}

func setSetting(ctx context.Context, d *Deps, key, value string) error {
	return d.Store.SetSetting(ctx, db.SetSettingParams{Key: key, Value: value})
}

func loadLastWordfence(ctx context.Context, d *Deps) (last lastWordfence, err error) {
	text, err := d.Store.Setting(ctx, settingWordfenceLast)
	if err != nil || text == "" {
		return last, err
	}
	if err := json.Unmarshal([]byte(text), &last); err != nil {
		return last, fmt.Errorf("read %s: %w", settingWordfenceLast, err)
	}
	return last, nil
}

func lookForWordPressHoles(ctx context.Context, r *Run, _ struct{}) (err error) {
	on := func() bool {
		value, err := r.Store.Setting(context.WithoutCancel(ctx), SettingWordPressHoles)
		return err == nil && value == "1"
	}
	if !on() { // switched off while the job waited
		return nil
	}
	key, err := WordfenceKey(ctx, r.Deps)
	if err != nil {
		return err
	}
	if key == "" {
		return errors.New("the key of Wordfence is missing. Enter it under Security")
	}
	wait, err := settingTime(ctx, r.Store, settingWordfenceWait)
	if err != nil {
		return err
	}
	if time.Now().Before(wait) {
		return &wordfence.Busy{Until: wait}
	}
	if err := setSettingTime(ctx, r.Store, settingWordfenceTried, time.Now()); err != nil {
		return err
	}
	sites, failed, err := wordPressSites(ctx, r)
	if err != nil {
		return err
	}
	defer func() { // when somebody switches it off in the meantime
		if !on() {
			err = errors.Join(err, StopWordPressHoles(context.WithoutCancel(ctx), r.Deps))
		}
	}()
	affected, err := askWordfence(ctx, r, key, sites)
	if err != nil {
		return err
	}
	r.Result = fmt.Sprintf("WordPress sites with known holes: %d of %d", affected, len(sites))
	if failed > 0 {
		return fmt.Errorf("WordPress of %d sites gave no list of its plugins. The log names them", failed)
	}
	return nil
}

type wordPressSite struct {
	site     db.Site
	software []wordfence.Software
}

func wordPressSites(ctx context.Context, r *Run) (out []wordPressSite, failed int, err error) {
	sites, err := r.Store.ListSites(ctx)
	if err != nil {
		return nil, 0, err
	}
	for _, site := range sites {
		c, err := siteconf.Parse(site)
		if err != nil {
			return nil, 0, err
		}
		if site.App != "wordpress" || c.Kind != "php" || site.State != "active" && site.State != "failed" {
			if err := forgetWordPressHoles(ctx, r.Deps, site.ID); err != nil {
				return nil, 0, err
			}
			continue
		}
		list, err := r.Agent.SiteWordpressExtensions(ctx, ops.SiteWordpressExtensionsIn{Name: site.Name})
		if err == nil {
			err = saveExtensions(ctx, r.Deps, site, list)
		}
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		if err != nil {
			failed++
			r.Printf("%s: %v", site.Name, err)
			continue
		}
		out = append(out, wordPressSite{site, wordPressSoftware(list)})
	}
	return out, failed, nil
}

func wordPressSoftware(list ops.SiteWordpressExtensionsOut) []wordfence.Software {
	out := []wordfence.Software{{Kind: wordfence.Core, Version: list.Version}}
	for _, e := range list.Extensions {
		out = append(out, wordfence.Software{Kind: e.Kind, Slug: e.Slug, Version: e.Version})
	}
	return out
}

// askWordfence downloads the list only if there is something to compare it with, and stores what it says.
func askWordfence(ctx context.Context, r *Run, key string, sites []wordPressSite) (affected int, err error) {
	if len(sites) == 0 {
		return 0, nil
	}
	last, err := loadLastWordfence(ctx, r.Deps)
	if err != nil {
		return 0, err
	}
	software := map[int64][]wordfence.Software{}
	for _, s := range sites {
		software[s.site.ID] = s.software
	}
	now := lastWordfence{Installed: checksumOf(software)}
	if now.Installed == last.Installed {
		now.Seen = last.Seen
	}
	r.Printf("Downloading the list of Wordfence")
	found, seen, err := wordfenceAPI.Look(ctx, key, software, now.Seen)
	unchanged := errors.Is(err, wordfence.ErrUnchanged)
	if err != nil && !unchanged {
		return 0, errors.Join(err, noteRefusal(ctx, r.Deps, err))
	}
	if found.Unclear > 0 {
		r.Printf("%d entries of the list can't be read", found.Unclear)
	}
	at := time.Now().Unix()
	for _, s := range sites {
		holes := found.Holes[s.site.ID]
		if unchanged {
			if holes, err = storedWordPressHoles(ctx, r.Deps, s.site.ID); err != nil {
				return 0, err
			}
		}
		r.Printf("%s: %d plugins and themes, %d known holes", s.site.Name, len(s.software)-1, len(holes))
		if len(holes) > 0 {
			affected++
		}
		if err := saveWordPressHoles(ctx, r.Deps, s.site, holes, at); err != nil {
			if _, gone := r.Store.GetSite(ctx, s.site.ID); errors.Is(gone, sql.ErrNoRows) {
				continue // deleted in the meantime
			}
			return 0, err
		}
	}
	if !unchanged {
		if err := saveNotices(ctx, r.Deps, found.Notices); err != nil {
			return 0, err
		}
	}
	now.At, now.Seen = at, seen
	raw, err := json.Marshal(now)
	if err != nil {
		return 0, err
	}
	return affected, errors.Join(setSetting(ctx, r.Deps, settingWordfenceLast, string(raw)), setSetting(ctx, r.Deps, settingWordfenceWait, ""), ClearAlert(ctx, r.Deps, wordfenceKeyAlert))
}

func storedWordPressHoles(ctx context.Context, d *Deps, siteID int64) (holes []advisories.Hole, err error) {
	row, err := d.Store.GetWordPress(ctx, siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return holes, json.Unmarshal([]byte(row.Holes), &holes)
}

func saveNotices(ctx context.Context, d *Deps, notices []wordfence.Notice) error {
	raw, err := json.Marshal(append([]wordfence.Notice{}, notices...))
	if err != nil {
		return err
	}
	return setSetting(ctx, d, settingWordfenceNotes, string(raw))
}

// WordPressHolesNotices are the copyright notices of the entries that were found, as Wordfence sent them.
func WordPressHolesNotices(ctx context.Context, d *Deps) (notices []wordfence.Notice, err error) {
	text, err := d.Store.Setting(ctx, settingWordfenceNotes)
	if err != nil || text == "" {
		return nil, err
	}
	return notices, json.Unmarshal([]byte(text), &notices)
}

// noteRefusal keeps the panel from asking too often, and says when only a person can help.
func noteRefusal(ctx context.Context, d *Deps, cause error) error {
	var busy *wordfence.Busy
	if errors.As(cause, &busy) {
		return setSettingTime(ctx, d.Store, settingWordfenceWait, busy.Until)
	}
	if errors.Is(cause, wordfence.ErrKey) {
		return RaiseAlert(ctx, d, Alert{
			Key: wordfenceKeyAlert, Severity: "warning", Title: "Nobody looks for known holes in WordPress",
			Detail: "Wordfence refuses the key of this server. Create a new one there and enter it under Security.",
		})
	}
	return nil
}

func checksumOf(software map[int64][]wordfence.Software) string {
	raw, _ := json.Marshal(software) // sorts the sites; only numbers and texts
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func wordPressHolesKey(siteID int64) string {
	return wordPressHolesPrefix + strconv.FormatInt(siteID, 10)
}

func forgetWordPressHoles(ctx context.Context, d *Deps, siteID int64) error {
	return errors.Join(d.Store.SetWordPressHoles(ctx, db.SetWordPressHolesParams{SiteID: siteID, Holes: "[]"}), ClearAlert(ctx, d, wordPressHolesKey(siteID)))
}

func saveWordPressHoles(ctx context.Context, d *Deps, site db.Site, holes []advisories.Hole, at int64) error {
	raw, err := json.Marshal(append([]advisories.Hole{}, holes...))
	if err != nil {
		return err
	}
	if err := d.Store.SetWordPressHoles(ctx, db.SetWordPressHolesParams{SiteID: site.ID, Holes: string(raw), HolesAt: at}); err != nil {
		return err
	}
	if len(holes) == 0 {
		return ClearAlert(ctx, d, wordPressHolesKey(site.ID))
	}
	return RaiseAlert(ctx, d, wordPressHolesAlert(site, holes))
}

// wordPressHolesAlert is sent again when the holes are others than before.
func wordPressHolesAlert(site db.Site, holes []advisories.Hole) Alert {
	severity := "warning"
	var ids, names []string
	for _, h := range holes {
		if h.Severity == "critical" || h.Severity == "high" {
			severity = "critical"
		}
		ids, names = append(ids, h.ID), append(names, h.Package)
	}
	slices.Sort(ids)
	slices.Sort(names)
	names = slices.Compact(names)
	list := strings.Join(names[:min(len(names), holesInAlert)], ", ")
	if more := len(names) - holesInAlert; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return Alert{
		Key: wordPressHolesKey(site.ID), SiteID: &site.ID, Severity: severity, Title: "WordPress on " + site.Name + " has known security holes",
		Detail: fmt.Sprintf("Known holes: %d, in %s. Install the updates, or switch off and delete what has none.", len(holes), list), Cause: strings.Join(slices.Compact(ids), " "),
	}
}

// StopWordPressHoles forgets the results: old ones would look like an answer.
func StopWordPressHoles(ctx context.Context, d *Deps) error {
	return errors.Join(d.Store.ClearWordPressHoles(ctx), setSetting(ctx, d, settingWordfenceLast, ""), setSetting(ctx, d, settingWordfenceNotes, ""), clearStaleAlerts(ctx, d, wordPressHolesPrefix, func(string) bool { return false }))
}

func wordPressHolesDue(ctx context.Context, d *Deps) (bool, error) {
	on, err := d.Store.Setting(ctx, SettingWordPressHoles)
	if err != nil || on != "1" {
		return false, err
	}
	tried, err := settingTime(ctx, d.Store, settingWordfenceTried)
	if err != nil {
		return false, err
	}
	wait, err := settingTime(ctx, d.Store, settingWordfenceWait)
	if err != nil {
		return false, err
	}
	if wait.After(tried) { // the last look didn't get the list
		return time.Now().After(wait), nil
	}
	return time.Since(tried) >= holesEvery, nil
}

func init() {
	Handle(wordPressHoles, lookForWordPressHoles)
	Every("known holes in WordPress", time.Hour, func(ctx context.Context, d *Deps) error {
		due, err := wordPressHolesDue(ctx, d)
		if err != nil || !due {
			return err
		}
		spec := WordPressHolesSpec()
		spec.Actor = "system"
		return enqueueAndWake(ctx, d, spec)
	})
}
