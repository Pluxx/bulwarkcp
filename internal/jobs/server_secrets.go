package jobs

import (
	"context"
	"database/sql"
	"errors"
)

// ServerSecrets returns the passwords of the mail provider and the panel's own backup, and the key of Wordfence.
func ServerSecrets(ctx context.Context, d *Deps) ([]string, error) {
	var out []string
	relay, err := d.Store.GetMailRelay(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	plan, err := d.Store.GetPanelBackupPlan(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	for _, sealed := range []struct {
		label string
		value []byte
	}{{MailPasswordLabel, relay.PasswordEnc}, {panelPasswordLabel, plan.PasswordEnc}} {
		if len(sealed.value) == 0 {
			continue
		}
		secret, err := d.Box.Open(sealed.label, sealed.value)
		if err != nil {
			return nil, err
		}
		out = append(out, string(secret))
	}
	key, err := WordfenceKey(ctx, d)
	return append(out, key), err
}
