package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/sitemail"
	"bulwarkcp/internal/store/db"
)

const mailTestsPerMinute = 3

func (s *Server) GetMail(ctx context.Context, _ apigen.GetMailRequestObject) (apigen.GetMailResponseObject, error) {
	out := apigen.GetMail200JSONResponse{Port: 587, Security: apigen.MailSecurity(sitemail.STARTTLS), HourlyLimit: 100}
	relay, err := s.Store.GetMailRelay(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		out = apigen.GetMail200JSONResponse{Host: relay.Host, Port: int(relay.Port), Security: apigen.MailSecurity(relay.Security), Username: relay.Username,
			PasswordSet: len(relay.PasswordEnc) > 0, Sender: relay.Sender, HourlyLimit: int(relay.HourlyLimit)}
	}
	status, err := s.Agent.MailStatus(ctx, ops.MailStatusIn{})
	if err != nil {
		return nil, err
	}
	sites, err := s.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	ids := map[string]int64{}
	for _, site := range sites {
		if site.State != "trashed" {
			ids[site.Name] = site.ID
		}
	}
	out.Sites = make([]mailSite, 0, len(status.Sites))
	for _, c := range status.Sites {
		if id, ok := ids[c.Site]; ok {
			out.Sites = append(out.Sites, mailSite{SiteID: id, Site: c.Site, Sent: c.Sent, Failed: c.Failed, Refused: c.Refused, LastError: c.LastError})
		}
	}
	return out, nil
}

// mailSite is the unnamed type of the generated code.
type mailSite = struct {
	Failed    int64  `json:"failed"`
	LastError string `json:"last_error"`

	// Refused Over the limit
	Refused int64  `json:"refused"`
	Sent    int64  `json:"sent"`
	Site    string `json:"site"`
	SiteID  int64  `json:"site_id"`
}

func (s *Server) SetMail(ctx context.Context, in apigen.SetMailRequestObject) (apigen.SetMailResponseObject, error) {
	body := *in.Body
	body.Host, body.Sender = strings.ToLower(strings.TrimSpace(body.Host)), strings.TrimSpace(body.Sender)
	if err := checkMailInput(body); err != nil {
		return nil, err
	}
	note(ctx, "host", body.Host)
	note(ctx, "port", body.Port)
	note(ctx, "hourly_limit", body.HourlyLimit)
	note(ctx, "new_password", body.Password != nil)
	var jobID int64
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		old, err := q.GetMailRelay(ctx)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		password, err := s.mailPassword(old, body)
		if err != nil {
			return err
		}
		if err := q.SetMailRelay(ctx, db.SetMailRelayParams{Host: body.Host, Port: int64(body.Port), Security: string(body.Security), Username: body.Username,
			PasswordEnc: password, Sender: body.Sender, HourlyLimit: int64(body.HourlyLimit)}); err != nil {
			return err
		}
		jobID, err = s.enqueueIn(ctx, q, jobs.MailApplySpec())
		return err
	})
	if err != nil {
		return nil, err
	}
	s.announce(ctx, jobID)
	return apigen.SetMail202JSONResponse{JobID: jobID}, nil
}

func checkMailInput(in apigen.MailInput) error {
	switch {
	case validate.Domain(in.Host) != nil || strings.HasPrefix(in.Host, "*"):
		return badInput("host", "Enter the name of your provider's mail server, such as smtp.example.com.")
	case in.Port < 1 || in.Port > 65535:
		return badInput("port", "Enter a port. Most providers use 587 with STARTTLS or 465 with TLS.")
	case !in.Security.Valid():
		return badInput("security", "Choose STARTTLS or TLS.")
	case validate.EnvValue(in.Username) != nil || len(in.Username) > 320:
		return badInput("username", "Enter the user name in one line.")
	case in.Password != nil && (validate.EnvValue(*in.Password) != nil || len(*in.Password) > 1024):
		return badInput("password", "Enter the password in one line.")
	case validate.Email(in.Sender) != nil || !sitemail.PlainAddress(in.Sender):
		return badInput("sender", "Enter a plain email address, such as server@example.com.")
	case in.HourlyLimit < 1 || in.HourlyLimit > 100000:
		return badInput("hourly_limit", "Enter a number from 1 to 100000.")
	}
	return nil
}

// mailPassword returns the sealed password to store. The old one never goes to another server or account by itself.
func (s *Server) mailPassword(old db.MailRelay, in apigen.MailInput) ([]byte, error) {
	switch {
	case in.Username == "" && deref(in.Password) != "":
		return nil, badInput("username", "Enter the user name that belongs to the password.")
	case in.Username == "":
		return nil, nil
	case deref(in.Password) != "":
		return s.Box.Seal(jobs.MailPasswordLabel, []byte(*in.Password)), nil
	case in.Password != nil, len(old.PasswordEnc) == 0:
		return nil, badInput("password", "Enter the password, or leave the user name empty if your provider needs neither.")
	case old.Host != in.Host || old.Username != in.Username:
		return nil, badInput("password", "Enter the password again, because the server or the user name has changed.")
	}
	return old.PasswordEnc, nil
}

func (s *Server) TestMail(ctx context.Context, _ apigen.TestMailRequestObject) (apigen.TestMailResponseObject, error) {
	person := who(ctx).User
	if !s.mailTests.allow(strconv.FormatInt(person.ID, 10), mailTestsPerMinute) {
		return nil, problem(http.StatusTooManyRequests, "too_many", "Too many test messages at once. Wait a minute.")
	}
	_, err := s.Agent.MailTest(agentCtx(ctx), ops.MailTestIn{To: person.Email})
	switch ops.ErrorCode(err) {
	case "conflict":
		return nil, problem(http.StatusConflict, "conflict", "Save a mail provider first, and wait until its job is done.")
	case "failed":
		return nil, problem(http.StatusBadGateway, "send_failed", "%s", err)
	}
	return apigen.TestMail204Response{}, err
}
