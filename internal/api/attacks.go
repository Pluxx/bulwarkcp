package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

const (
	settingAttackPlace = "attack_map_place"
	attacksAge         = time.Minute
	attacksFailedAge   = 10 * time.Second // everybody who waited for a failure gets it, instead of one after the other trying again
	attacksTimeout     = 2 * time.Minute
	auditCountriesTime = 3 * time.Second
)

var errFeatureOff = problem(http.StatusForbidden, "feature_off", "This feature is switched off. An owner can switch it on under Settings, Features.")

// attackAnswers keeps the last answer for each period, because counting takes seconds. Nothing else remembers an attempt.
type attackAnswers struct{ hour, day, week attackAnswer }

type attackAnswer struct {
	mu  sync.Mutex // held while the agent counts, so that many open pages cause one count
	at  time.Time
	out ops.LogsAttacksOut
	err error
}

func (a *attackAnswers) of(hours apigen.GetAttacksParamsHours) *attackAnswer {
	switch hours {
	case 1:
		return &a.hour
	case 168:
		return &a.week
	}
	return &a.day
}

func (a *attackAnswers) forget() {
	for _, answer := range []*attackAnswer{&a.hour, &a.day, &a.week} {
		go answer.forget() // one that is being counted ends first
	}
}

func (a *attackAnswer) forget() { a.forgetOf(nil) }

// forgetOf leaves an answer alone that came after the given time.
func (a *attackAnswer) forgetOf(at *time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if at == nil || a.at.Equal(*at) {
		a.at, a.out, a.err = time.Time{}, ops.LogsAttacksOut{}, nil
	}
}

func (a *attackAnswer) fresh() bool {
	age := attacksAge
	if a.err != nil {
		age = attacksFailedAge
	}
	return time.Since(a.at) < age
}

// get goes on when the caller gives up: the next one gets the answer.
func (a *attackAnswer) get(ctx context.Context, agent Agent, hours int, allowed func() bool) (ops.LogsAttacksOut, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil {
		return ops.LogsAttacksOut{}, ctx.Err()
	}
	if !allowed() { // switched off while this request waited
		return ops.LogsAttacksOut{}, errFeatureOff
	}
	if a.fresh() {
		return a.out, a.err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), attacksTimeout)
	defer cancel()
	a.out, a.err = agent.LogsAttacks(ctx, ops.LogsAttacksIn{Hours: hours})
	if a.at = time.Now(); ops.ErrorCode(a.err) == "not_loaded" { // costs nothing, and ends as soon as the list is there
		a.at = time.Time{}
	} else if at := a.at; len(a.out.Sources) > 0 { // addresses don't stay in memory
		time.AfterFunc(attacksAge, func() { a.forgetOf(&at) })
	}
	return a.out, a.err
}

func (s *Server) GetAttacks(ctx context.Context, in apigen.GetAttacksRequestObject) (apigen.GetAttacksResponseObject, error) {
	hours := apigen.GetAttacksParamsHours(24)
	if in.Params.Hours != nil {
		hours = *in.Params.Hours
	}
	if !hours.Valid() {
		return nil, badInput("hours", "Choose 1, 24 or 168 hours.")
	}
	found, err := s.attacks.of(hours).get(agentCtx(ctx), s.Agent, int(hours), func() bool { return features.Enabled(ctx, s.Store, "attackmap") })
	if ops.ErrorCode(err) == "not_loaded" {
		return nil, s.noCountries(ctx)
	}
	if err != nil {
		return nil, err
	}
	place, err := s.attackPlace(ctx)
	if err != nil {
		return nil, err
	}
	return apigen.GetAttacks200JSONResponse{
		Home: found.Home, Web: found.Web, Truncated: found.Truncated, Place: place,
		Countries: mapAll(found.Countries, func(c ops.AttackCountry) apigen.AttackCountry {
			return apigen.AttackCountry{Code: c.Code, SSH: c.SSH, Panel: c.Panel, Web: c.Web}
		}),
		Sources: mapAll(found.Sources, func(a ops.AttackSource) apigen.AttackSource {
			return apigen.AttackSource{Address: a.Address, Code: a.Code, Kind: apigen.AttackSourceKind(a.Kind), Count: a.Count}
		}),
	}, nil
}

func (s *Server) noCountries(ctx context.Context) error {
	loading, err := jobs.CountriesLoading(ctx, s.Store.Queries)
	if err != nil {
		return err
	}
	if loading {
		return problem(http.StatusConflict, "not_loaded", "The list of countries is still being loaded. This takes about a minute.")
	}
	return problem(http.StatusConflict, "not_loaded", "The list of countries could not be loaded; the job says why. Check that this server reaches ftp.ripe.net, then switch the attack map off and on again. Otherwise the panel tries again within a few hours.")
}

// attackPlace returns nil until somebody sets it.
func (s *Server) attackPlace(ctx context.Context) (*apigen.MapPlace, error) {
	raw, err := s.Store.Setting(ctx, settingAttackPlace)
	if err != nil || raw == "" {
		return nil, err
	}
	place := new(apigen.MapPlace)
	if err := json.Unmarshal([]byte(raw), place); err != nil {
		return nil, fmt.Errorf("read the place on the attack map: %w", err)
	}
	return place, nil
}

func (s *Server) SetAttackPlace(ctx context.Context, in apigen.SetAttackPlaceRequestObject) (apigen.SetAttackPlaceResponseObject, error) {
	place := *in.Body
	if place.Lat < -60 || place.Lat > 84 {
		return nil, badInput("lat", "The latitude must be between -60 and 84.")
	}
	if place.Lon < -180 || place.Lon > 180 {
		return nil, badInput("lon", "The longitude must be between -180 and 180.")
	}
	note(ctx, "lat", place.Lat)
	note(ctx, "lon", place.Lon)
	return apigen.SetAttackPlace204Response{}, s.Store.SetSetting(ctx, db.SetSettingParams{Key: settingAttackPlace, Value: toJSON(place)})
}

// auditCountries answers by the address as it is stored. The page works without it, so problems only go to the log.
func (s *Server) auditCountries(ctx context.Context, rows []db.Audit) map[string]string {
	if len(rows) == 0 || !features.Enabled(ctx, s.Store, "attackmap") {
		return nil
	}
	seen := map[string]bool{}
	var stored, addresses []string
	for _, row := range rows {
		a, err := netip.ParseAddr(row.Ip)
		if err != nil || seen[row.Ip] {
			continue
		}
		seen[row.Ip] = true
		stored, addresses = append(stored, row.Ip), append(addresses, a.Unmap().WithZone("").String())
	}
	if len(addresses) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(agentCtx(ctx), auditCountriesTime)
	defer cancel()
	found, err := s.Agent.CountriesFind(ctx, ops.CountriesFindIn{Addresses: addresses})
	if err != nil || len(found.Codes) != len(stored) {
		s.Log.Warn("countries of the audit log", "codes", len(found.Codes), "error", err)
		return nil
	}
	countries := map[string]string{}
	for i, code := range found.Codes {
		countries[stored[i]] = code
	}
	return countries
}
