package api

import (
	"context"
	"net/http"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/secrets"
)

func (s *Server) GetSSH(ctx context.Context, _ apigen.GetSSHRequestObject) (apigen.GetSSHResponseObject, error) {
	l, err := s.Agent.SSHShow(ops.WithActor(ctx, who(ctx).Name()), ops.SSHShowIn{})
	if err != nil {
		return nil, err
	}
	out := apigen.GetSSH200JSONResponse{
		Installed: l.Installed, Port: l.Port, RootLogin: apigen.SSHSettingsRootLogin(l.RootLogin), PasswordLogin: l.PasswordLogin,
		PendingUntil: l.PendingUntil, Foreign: l.Foreign,
	}
	out.Admins = append(out.Admins, make([]struct {
		Keys int    `json:"keys"`
		User string `json:"user"`
	}, len(l.Admins))...)
	for i, a := range l.Admins {
		out.Admins[i].User, out.Admins[i].Keys = a.User, a.Keys
	}
	return out, nil
}

// ChangeSSH answers directly instead of through a job, because the token has to come back while there is time to try the new way in.
func (s *Server) ChangeSSH(ctx context.Context, in apigen.ChangeSSHRequestObject) (apigen.ChangeSSHResponseObject, error) {
	b := in.Body
	switch {
	case b.Port < 1 || b.Port > 65535:
		return nil, badInput("port", "Enter a port from 1 to 65535.")
	case !slices.Contains([]string{"no", "keys", "yes"}, string(b.RootLogin)):
		return nil, badInput("root_login", "Choose how root may sign in.")
	}
	note(ctx, "settings", b)
	ctx = ops.WithActor(ctx, who(ctx).Name())
	if err := jobs.SettleSSHMove(ctx, s.Store, s.Agent, s.Box); err != nil { // else the plan of this change would replace it
		return nil, sshRefusal(err)
	}
	now, err := s.Agent.SSHShow(ctx, ops.SSHShowIn{})
	if err != nil {
		return nil, err
	}
	move, err := jobs.PlanSSHMove(ctx, s.Store, now.Port, b.Port, now.PendingUntil > 0)
	if err != nil {
		return nil, err
	}
	same, err := move.KeepsSources(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	if !same {
		return nil, problem(http.StatusConflict, "firewall_rule", "The firewall would let other addresses reach SSH on port %d than now on port %d. Remove the rules for the new port that limit it, or add one with the addresses that are missing. Apply that under Firewall, then change the SSH port.", move.To, move.From)
	}
	token := secrets.Token()
	out, err := s.Agent.SSHApply(ctx, ops.SSHApplyIn{Port: b.Port, RootLogin: string(b.RootLogin), PasswordLogin: b.PasswordLogin, ConfirmToken: token})
	if err != nil {
		return nil, sshRefusal(err)
	}
	if err := jobs.RememberSSHMove(context.WithoutCancel(ctx), s.Store, move); err != nil { // nobody gets the token, so it goes back
		return nil, err
	}
	s.forgetFacts()
	return apigen.ChangeSSH200JSONResponse{ConfirmToken: token, Until: out.Until}, nil
}

// sshRefusal keeps the reasons of the agent, for which the page has texts of its own.
func sshRefusal(err error) error {
	switch code := ops.ErrorCode(err); code {
	case "port_taken", "no_admin_key", "no_other_admin", "foreign_setting", "port_high", "not_restored":
		return problem(http.StatusConflict, code, "%s", err.Error())
	}
	return err
}

func (s *Server) ConfirmSSH(ctx context.Context, in apigen.ConfirmSSHRequestObject) (apigen.ConfirmSSHResponseObject, error) {
	if validate.Token(in.Body.ConfirmToken) != nil {
		return nil, badInput("confirm_token", "This isn't the token of an SSH change.")
	}
	ctx = ops.WithActor(ctx, who(ctx).Name())
	defer s.forgetFacts()
	_, err := s.Agent.SSHConfirm(ctx, ops.SSHConfirmIn{ConfirmToken: in.Body.ConfirmToken})
	switch ops.ErrorCode(err) {
	case "not_found":
		return nil, problem(http.StatusConflict, "reverted", "The two minutes are over: the previous SSH settings are back. Apply the change again to keep it.")
	case "denied":
		return nil, problem(http.StatusConflict, "replaced", "Somebody changed the SSH settings again meanwhile. Look at what is in force now.")
	}
	if err != nil {
		return nil, sshRefusal(err)
	}
	// If this fails, the same confirmation can be sent again.
	return apigen.ConfirmSSH204Response{}, jobs.FollowSSHMove(context.WithoutCancel(ctx), s.Store, s.Agent, s.Box)
}

// forgetFacts lets the next security report ask the server again.
func (s *Server) forgetFacts() {
	s.facts.mu.Lock()
	defer s.facts.mu.Unlock()
	s.facts.at = time.Time{}
}

// sshCheck offers no repair: a change of the way into the server needs somebody who tries it before the old one is gone.
func sshCheck(l *ops.SSHShowOut) securityCheck {
	c := newCheck("ssh", "SSH sign-in", "Programs all over the internet guess passwords day and night. A key can't be guessed.")
	switch {
	case l == nil:
		return c
	case !l.Installed:
		return c.is(stateOK, "This server has no SSH server.")
	case l.PendingUntil > 0 && l.PendingUntil < time.Now().Unix():
		return c.is(stateCritical, "Nobody confirmed the last change, but the previous settings aren't back yet. The panel goes on trying. Look at the system log of the panel.")
	case l.PasswordLogin && l.RootLogin == "yes":
		return c.is(stateCritical, "Root can sign in with a password. Change it under Security, SSH.")
	case l.PasswordLogin:
		return c.is(stateWarning, "People can sign in with a password. Allow only keys under Security, SSH.")
	case l.PendingUntil > 0:
		return c.is(stateWarning, "A change waits for your confirmation under Security, SSH.")
	}
	return c.is(stateOK, "Only a key opens the server.")
}
