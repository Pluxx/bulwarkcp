package jobs

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"bulwarkcp/internal/policy"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const changeAlert = "changeset:"

// ChangeAlertKey is the key of the alert about change sets that wait for a person: one for each user behind them, however
// many there are.
func ChangeAlertKey(userID int64) string { return changeAlert + strconv.FormatInt(userID, 10) }

// clearDecidedChangeAlerts catches sets that nobody decided on a page: expired ones and those of paused agents.
func clearDecidedChangeAlerts(ctx context.Context, d *Deps) error {
	return clearStaleAlerts(ctx, d, changeAlert, func(name string) bool {
		userID, err := strconv.ParseInt(name, 10, 64)
		if err != nil {
			return false
		}
		waiting, err := d.Store.CountPendingChangeSets(ctx, db.CountPendingChangeSetsParams{UserID: userID, ExpiresAt: time.Now().Unix()})
		return err != nil || waiting.Total > 0
	})
}

// StopAgents pauses one agent, or all without an ID. It cancels what they proposed and the jobs that came from it.
// Call Wake after the commit, so that running jobs stop, too.
func StopAgents(ctx context.Context, q *db.Queries, agentID *int64, reason string) error {
	if err := q.PauseAgents(ctx, db.PauseAgentsParams{Reason: reason, AgentID: agentID}); err != nil {
		return fmt.Errorf("pause agents: %w", err)
	}
	if err := q.DeleteAgentGrants(ctx, agentID); err != nil {
		return fmt.Errorf("delete permissions of agents: %w", err)
	}
	if err := q.CancelAgentChangeSets(ctx, db.CancelAgentChangeSetsParams{Comment: reason, AgentID: agentID}); err != nil {
		return fmt.Errorf("cancel change sets: %w", err)
	}
	open, err := q.OpenJobsOfAgents(ctx, agentID)
	if err != nil {
		return fmt.Errorf("list jobs of agents: %w", err)
	}
	if err := cancelAll(ctx, q, open); err != nil {
		return err
	}
	return nil
}

// forgetSiteInPolicies runs when a site is deleted. Policies go by name, so a new site of that name would be open to agents.
func forgetSiteInPolicies(ctx context.Context, s *store.Store, name string) error {
	err := s.Tx(ctx, func(q *db.Queries) error {
		agents, err := q.ListAgentPolicies(ctx)
		if err != nil {
			return err
		}
		for _, a := range agents {
			text, err := policy.WithoutSite(a.Policy, name)
			if err != nil { // better stopped than with access to the wrong site
				err = StopAgents(ctx, q, &a.ID, "A site was deleted, and this policy could not be checked for it. Remove the site from the policy.")
			} else if text != a.Policy {
				err = q.SetAgentPolicy(ctx, db.SetAgentPolicyParams{Policy: text, ID: a.ID})
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("remove the site from the policies of agents: %w", err)
	}
	Wake()
	return nil
}

// StopAllAgents also takes away their tokens: only a person who resumes an agent and makes a new one lets it in again.
func StopAllAgents(ctx context.Context, s *store.Store, reason string) error {
	err := s.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteAgentTokens(ctx, nil); err != nil {
			return fmt.Errorf("delete tokens of agents: %w", err)
		}
		if err := q.DeleteAgentConnections(ctx, nil); err != nil {
			return fmt.Errorf("disconnect the apps of agents: %w", err)
		}
		return StopAgents(ctx, q, nil, reason)
	})
	if err == nil {
		Wake()
	}
	return err
}

func init() {
	// Runs with the features off too: what people wrote must not stay longer because the assistant was switched off.
	Every("ai cleanup", time.Hour, func(ctx context.Context, d *Deps) error {
		now := time.Now()
		return errors.Join(
			d.Store.ExpireChangeSets(ctx, now.Unix()),
			d.Store.FailStuckChangeSets(ctx, now.Add(-time.Hour).Unix()),
			clearDecidedChangeAlerts(ctx, d),
			d.Store.DeleteOldAgentAccess(ctx, now.Unix()),
			d.Store.DeleteOldConnections(ctx, now.Unix()),
			d.Store.DeleteOldConversations(ctx, now.AddDate(0, 0, -30).Unix()),
			d.Store.DeleteOldToolCalls(ctx, now.AddDate(0, 0, -90).Unix()),
			d.Store.DeleteOldChangeSets(ctx, now.AddDate(0, 0, -90).Unix()),
			d.Store.DeleteOldAiUsage(ctx, now.UTC().AddDate(-1, 0, 0).Format("2006-01")),
		)
	})
}
