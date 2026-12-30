package api

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func (s *Server) ListUsers(ctx context.Context, _ apigen.ListUsersRequestObject) (apigen.ListUsersResponseObject, error) {
	rows, err := s.Store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := apigen.ListUsers200JSONResponse{}
	for _, u := range rows {
		user, err := s.userOut(ctx, u)
		if err != nil {
			return nil, err
		}
		out = append(out, user)
	}
	return out, nil
}

func (s *Server) InviteUser(ctx context.Context, in apigen.InviteUserRequestObject) (apigen.InviteUserResponseObject, error) {
	if in.Body.Email == "" {
		return nil, badInput("email", "Enter an email address. The link works only for that address.")
	}
	role := auth.Role(in.Body.Role)
	if role != auth.RoleCustomer && !role.Has(auth.RoleViewer) {
		return nil, badInput("role", "Choose a role.")
	}
	limits, err := limitsIn(role, in.Body.Customer)
	if err != nil {
		return nil, err
	}
	base, err := s.inviteBase(ctx)
	if err != nil {
		return nil, err
	}
	token, expires, err := s.Auth.Invite(ctx, in.Body.Email, role, deref(in.Body.SiteIds), limits)
	note(ctx, "email", in.Body.Email)
	note(ctx, "role", in.Body.Role)
	// The token sits in the fragment: it reaches no server log and no referrer.
	return apigen.InviteUser200JSONResponse{URL: base + "/setup#" + url.QueryEscape(token), ExpiresAt: expires.Unix()}, err
}

func (s *Server) ListInvites(ctx context.Context, _ apigen.ListInvitesRequestObject) (apigen.ListInvitesResponseObject, error) {
	rows, err := s.Store.ListInvites(ctx, time.Now().Unix())
	return apigen.ListInvites200JSONResponse(mapAll(rows, func(i db.Invite) apigen.OpenInvite {
		role := auth.Role(i.Role)
		if i.Customer != "" {
			role = auth.RoleCustomer
		}
		return apigen.OpenInvite{ID: i.ID, Email: i.Email, Role: apigen.OpenInviteRole(role), ExpiresAt: i.ExpiresAt}
	})), err
}

func (s *Server) RevokeInvite(ctx context.Context, in apigen.RevokeInviteRequestObject) (apigen.RevokeInviteResponseObject, error) {
	return apigen.RevokeInvite204Response{}, found(s.Store.RevokeInvite(ctx, in.ID))
}

func (s *Server) UpdateUser(ctx context.Context, in apigen.UpdateUserRequestObject) (apigen.UpdateUserResponseObject, error) {
	role := auth.Role(in.Body.Role)
	if role != auth.RoleCustomer && !role.Has(auth.RoleViewer) {
		return nil, badInput("role", "Choose a role.")
	}
	limits, err := limitsIn(role, in.Body.Customer)
	if err != nil {
		return nil, err
	}
	stored := role
	if role == auth.RoleCustomer {
		stored = auth.RoleViewer
	}
	note(ctx, "role", in.Body.Role)
	note(ctx, "disabled", in.Body.Disabled)
	var started, stopped []int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		before, err := q.GetUser(ctx, in.ID)
		if err != nil {
			return notFoundOr(err)
		}
		if err := q.UpdateUserAccess(ctx, db.UpdateUserAccessParams{Role: string(stored), Disabled: flag(in.Body.Disabled), ID: in.ID}); err != nil {
			return err
		}
		if in.Body.Disabled { // or the old ones would work again once the account is enabled
			if err := auth.EndAccess(ctx, q, in.ID); err != nil {
				return err
			}
		}
		granted, err := q.ListGrants(ctx, in.ID)
		if err != nil {
			return err
		}
		// A copy that runs was started with what the person could do then.
		if in.Body.Disabled || role == auth.RoleCustomer || !stored.Has(auth.Role(before.Role)) || !sameSites(granted, in.Body.SiteIds) {
			if stopped, err = jobs.CancelDriveCopies(ctx, q, jobs.CopiesOf(in.ID)); err != nil {
				return err
			}
		}
		if err := q.DeleteGrants(ctx, in.ID); err != nil {
			return err
		}
		for _, site := range in.Body.SiteIds {
			if err := q.AddGrant(ctx, db.AddGrantParams{UserID: in.ID, SiteID: site}); err != nil {
				return err
			}
		}
		if started, err = s.saveCustomer(ctx, q, before, limits, in.Body.Disabled); err != nil {
			return err
		}
		id, err := jobs.EnqueueQuotas(ctx, q, func(spec jobs.Spec) (int64, error) { return s.enqueueIn(ctx, q, spec) })
		if err != nil {
			return err
		}
		if id != 0 {
			started = append(started, id)
		}
		return ownerLeft(ctx, q)
	})
	if err == nil {
		for _, id := range append(started, stopped...) {
			s.announce(ctx, id)
		}
	}
	return apigen.UpdateUser204Response{}, err
}

func sameSites(old, new []int64) bool {
	return slices.Equal(slices.Sorted(slices.Values(old)), slices.Sorted(slices.Values(new)))
}

func ownerLeft(ctx context.Context, q *db.Queries) error {
	n, err := q.CountActiveOwners(ctx)
	if err == nil && n == 0 {
		err = problem(http.StatusConflict, "last_owner", "The panel needs at least one active owner.")
	}
	return err
}

func (s *Server) DeleteUser(ctx context.Context, in apigen.DeleteUserRequestObject) (apigen.DeleteUserResponseObject, error) {
	var started []int64
	var drives []db.Drife
	err := s.Store.Tx(ctx, func(q *db.Queries) (err error) {
		if started, err = s.suspendSitesOf(ctx, q, in.ID); err != nil {
			return err
		}
		stopped, err := jobs.CancelDriveCopies(ctx, q, jobs.CopiesOf(in.ID)) // while the jobs still name the person
		if err != nil {
			return err
		}
		started = append(started, stopped...)
		if drives, err = jobs.AllDrives(ctx, q); err != nil {
			return err
		}
		drives = slices.DeleteFunc(drives, func(d db.Drife) bool { return d.UserID != in.ID })
		if err := q.DeleteUser(ctx, in.ID); err != nil {
			return err
		}
		return ownerLeft(ctx, q)
	})
	if err == nil {
		for _, id := range started {
			s.announce(ctx, id)
		}
		s.clearGuessing(ctx, in.ID)
		if features.Enabled(ctx, s.Store, jobs.DrivesFeature) {
			jobs.RevokeDrives(ctx, s.deps(), drives, s.clouds.client)
		}
		err = jobs.EndBrowserAlert(ctx, s.deps(), jobs.NewBrowserKey(in.ID))
	}
	return apigen.DeleteUser204Response{}, err
}

// ResetSecondFactor is something an attacker can provoke who has the password, but not the codes: they lock the person out and wait.
func (s *Server) ResetSecondFactor(ctx context.Context, in apigen.ResetSecondFactorRequestObject) (apigen.ResetSecondFactorResponseObject, error) {
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		user, err := q.GetUser(ctx, in.ID)
		if err != nil {
			return notFoundOr(err)
		}
		known, err := auth.PasswordKnown(ctx, q, user)
		if err != nil {
			return err
		}
		if known {
			return problem(http.StatusConflict, "password_known", "Somebody who has the password of %s guesses codes. After a reset, that person could set up the second factor. If %s can still sign in, the password has to be changed first. If not, run this on the server, which also replaces the password: sudo bulwarkcp reset-2fa <email>", user.Name, user.Name)
		}
		return auth.ResetFactors(ctx, q, in.ID)
	})
	return apigen.ResetSecondFactor204Response{}, err
}
