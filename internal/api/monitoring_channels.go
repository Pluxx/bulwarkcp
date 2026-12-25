package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/notify"
	"bulwarkcp/internal/store/db"
)

const maxChannels = 20

func (s *Server) ListChannels(ctx context.Context, _ apigen.ListChannelsRequestObject) (apigen.ListChannelsResponseObject, error) {
	rows, err := s.Store.ListChannels(ctx)
	return apigen.ListChannels200JSONResponse(mapAll(rows, func(c db.Channel) apigen.Channel {
		return apigen.Channel{ID: c.ID, Name: c.Name, Kind: apigen.ChannelKind(c.Kind), MinSeverity: apigen.ChannelMinSeverity(c.MinSeverity), Enabled: c.Enabled != 0, LastError: c.LastError}
	})), err
}

// checkChannel cleans the settings and drops empty ones.
func checkChannel(in *apigen.ChannelInput) (notify.Config, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return nil, badInput("name", "Enter a name of up to 60 characters.")
	}
	if err := checkName(in.Name); err != nil {
		return nil, err
	}
	if !jobs.SeverityReaches(string(in.MinSeverity), "info") {
		return nil, badInput("min_severity", "Choose info, warning or critical.")
	}
	config := notify.Config{}
	for k, v := range in.Config {
		if v = strings.TrimSpace(v); v != "" {
			config[k] = v
		}
	}
	return config, nil
}

func validConfig(kind string, c notify.Config) error {
	var field *notify.FieldError
	if err := c.Check(kind); errors.As(err, &field) {
		return badInput(field.Field, "%s", field.Message)
	} else if err != nil {
		return err
	}
	return nil
}

func (s *Server) CreateChannel(ctx context.Context, in apigen.CreateChannelRequestObject) (apigen.CreateChannelResponseObject, error) {
	config, err := checkChannel(in.Body)
	if err != nil {
		return nil, err
	}
	kind := string(in.Body.Kind)
	if err := validConfig(kind, config); err != nil {
		return nil, err
	}
	rows, err := s.Store.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) >= maxChannels {
		return nil, problem(http.StatusConflict, "limit", "There are %d channels already, which is the maximum. Delete one first.", maxChannels)
	}
	note(ctx, "kind", kind)
	var id int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		id, err = q.CreateChannel(ctx, db.CreateChannelParams{Name: in.Body.Name, Kind: kind, ConfigEnc: []byte{}, MinSeverity: string(in.Body.MinSeverity), Enabled: flag(in.Body.Enabled)})
		if err != nil {
			return err
		}
		return s.saveChannel(ctx, q, id, in.Body, config) // the seal is bound to the id
	})
	return apigen.CreateChannel200JSONResponse{ID: id}, err
}

func (s *Server) saveChannel(ctx context.Context, q *db.Queries, id int64, in *apigen.ChannelInput, config notify.Config) error {
	sealed, err := s.Box.SealJSON(jobs.ChannelLabel(id), config)
	if err != nil {
		return err
	}
	return q.UpdateChannel(ctx, db.UpdateChannelParams{Name: in.Name, Kind: string(in.Kind), ConfigEnc: sealed, MinSeverity: string(in.MinSeverity), Enabled: flag(in.Enabled), ID: id})
}

func (s *Server) channel(ctx context.Context, id int64) (c db.Channel, config notify.Config, err error) {
	if c, err = s.Store.GetChannel(ctx, id); err != nil {
		return c, nil, notFoundOr(err)
	}
	err = s.Box.OpenJSON(jobs.ChannelLabel(id), c.ConfigEnc, &config)
	return c, config, err
}

// UpdateChannel keeps the stored settings when none are sent. Single ones are never filled in from the store, or a
// stored password could be sent to a new address.
func (s *Server) UpdateChannel(ctx context.Context, in apigen.UpdateChannelRequestObject) (apigen.UpdateChannelResponseObject, error) {
	old, stored, err := s.channel(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	config, err := checkChannel(in.Body)
	if err != nil {
		return nil, err
	}
	if len(config) == 0 && old.Kind == string(in.Body.Kind) {
		config = stored
	}
	if err := validConfig(string(in.Body.Kind), config); err != nil {
		return nil, err
	}
	return apigen.UpdateChannel204Response{}, s.saveChannel(ctx, s.Store.Queries, in.ID, in.Body, config)
}

func (s *Server) DeleteChannel(ctx context.Context, in apigen.DeleteChannelRequestObject) (apigen.DeleteChannelResponseObject, error) {
	n, err := s.Store.DeleteChannel(ctx, in.ID)
	if err == nil && n == 0 {
		return nil, errNotFound
	}
	return apigen.DeleteChannel204Response{}, err
}

// sendMessage is replaced in tests.
var sendMessage = notify.Sender{}.Send

func (s *Server) TestChannel(ctx context.Context, in apigen.TestChannelRequestObject) (apigen.TestChannelResponseObject, error) {
	c, config, err := s.channel(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	failure := sendMessage(ctx, c.Kind, config, notify.Message{
		Title: "This is a test", Text: "Alerts from this server will arrive here.", Severity: "info", Server: jobs.ServerName(ctx, s.Store), At: time.Now(),
	})
	text := ""
	if failure != nil {
		text = failure.Error()
	}
	if err := s.Store.SetChannelError(ctx, db.SetChannelErrorParams{LastError: text, ID: c.ID}); err != nil {
		return nil, err
	}
	if failure != nil {
		return nil, problem(http.StatusBadGateway, "send_failed", "%s", text)
	}
	return apigen.TestChannel204Response{}, nil
}
