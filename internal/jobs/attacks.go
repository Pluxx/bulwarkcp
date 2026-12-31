package jobs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"bulwarkcp/internal/agent/countries"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const (
	attackMapFeature = "attackmap"
	countriesJob     = "countries.sync"
	// settingCountriesTried is empty after a success.
	settingCountriesTried = "countries_tried_at"
	countriesMaxAge       = 30 * 24 * time.Hour
	countriesPause        = 6 * time.Hour // after a failure
)

// The file itself says whether it is there and how old it is, so this also holds after the panel was restored on another server.
var countriesFile = countries.Path

func loadCountries(ctx context.Context, r *Run) error {
	if err := setSettingTime(ctx, r.Store, settingCountriesTried, time.Now()); err != nil {
		return err
	}
	r.Printf("Loading the list of the five address registries")
	out, err := r.Agent.CountriesLoad(ctx, ops.CountriesLoadIn{})
	if err != nil {
		return fmt.Errorf("load the list of countries: %w", err)
	}
	r.Result = fmt.Sprintf("%d networks", out.Networks)
	return r.Store.SetSetting(context.WithoutCancel(ctx), db.SetSettingParams{Key: settingCountriesTried, Value: ""})
}

func forgetCountries(ctx context.Context, r *Run) error {
	if _, err := r.Agent.CountriesForget(ctx, ops.CountriesForgetIn{}); err != nil {
		return fmt.Errorf("delete the list of countries: %w", err)
	}
	return nil
}

// syncCountries runs under the lock of the switch, so that neither undoes the other.
func syncCountries(ctx context.Context, r *Run, _ struct{}) error {
	if features.Enabled(ctx, r.Store, attackMapFeature) {
		return loadCountries(ctx, r)
	}
	return forgetCountries(ctx, r)
}

// planCountries also finds a list that is missing or left over, for example because the panel was restored.
func planCountries(ctx context.Context, d *Deps, now time.Time) error {
	title := "Refresh the list of countries"
	if features.Enabled(ctx, d.Store, attackMapFeature) {
		if due, err := countriesDue(ctx, d, now); err != nil || !due {
			return err
		}
	} else {
		if _, err := os.Lstat(countriesFile); errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return fmt.Errorf("look for the list of countries: %w", err)
		}
		title = "Delete the list of countries"
	}
	waiting, err := d.Store.CountOpenJobsOfKind(ctx, countriesJob)
	if err != nil || waiting > 0 {
		return err
	}
	return enqueueAndWake(ctx, d, Spec{Kind: countriesJob, Title: title, Lock: SystemLock, Actor: "system", Args: struct{}{}})
}

func countriesDue(ctx context.Context, d *Deps, now time.Time) (bool, error) {
	list, err := countries.Open(countriesFile)
	if err != nil && !errors.Is(err, countries.ErrNotLoaded) {
		return false, err
	}
	if err == nil {
		list.Close()
		if !diskWorkDue(list.LoadedAt, now, countriesMaxAge) {
			return false, nil
		}
	}
	tried, err := settingTime(ctx, d.Store, settingCountriesTried)
	return err == nil && diskWorkDue(tried, now, countriesPause), err
}

// CountriesLoading may also be true while another feature is switched.
func CountriesLoading(ctx context.Context, q *db.Queries) (bool, error) {
	for _, kind := range []string{countriesJob, "feature.set"} {
		if n, err := q.CountOpenJobsOfKind(ctx, kind); err != nil || n > 0 {
			return n > 0, err
		}
	}
	return false, nil
}

func init() {
	Handle(countriesJob, syncCountries)
	Every("list of countries", time.Hour, func(ctx context.Context, d *Deps) error { return planCountries(ctx, d, time.Now()) })
}
