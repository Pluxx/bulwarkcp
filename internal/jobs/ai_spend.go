package jobs

import (
	"context"
	"fmt"
	"time"

	"bulwarkcp/internal/assistant"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

func AIMonth() string { return time.Now().UTC().Format("2006-01") }

var (
	ErrAIOff      = &assistant.Failure{Code: "switched_off", Message: "The assistant was switched off."}
	errLogAIOff   = &assistant.Failure{Code: "switched_off", Message: "The AI of the log check was switched off."}
	errBudgetUsed = &assistant.Failure{Code: "budget_used", Message: "The AI budget of this month is used up. An owner can raise it in the settings."}
	errBudgetLow  = &assistant.Failure{Code: "budget_used", Message: "What is left of this month's AI budget may not be enough for another answer. An owner can raise it in the settings."}
	errShareUsed  = &assistant.Failure{Code: "budget_used", Message: "Your share of this month's AI budget is used up. An owner can raise the budget in the settings."}
)

// AISpender is who pays for a call, what for, and where the data goes.
type AISpender struct {
	Store   *store.Store
	Purpose AIPurpose
	Pin     AIPin
	UserID  int64 // 0 for the panel itself
	Share   int64 // the part of the budget that one person may use; 1 or less for all of it
}

// Check says whether a call may be made now. It reads the settings again each time, since an answer can take minutes.
func (s AISpender) Check(ctx context.Context) error { return s.check(ctx, s.Store, 0) }

func (s AISpender) check(ctx context.Context, st *store.Store, cost int64) error {
	c, err := LoadAIConfig(ctx, st)
	if err != nil {
		return err
	}
	if err := s.allowed(ctx, st, c); err != nil {
		return err
	}
	return s.withinBudget(ctx, st, c.Budget*microPerCent, AIMonth(), cost)
}

func (s AISpender) allowed(ctx context.Context, st *store.Store, c AIConfig) error {
	same := c.Pin(s.Pin.Provider, s.Pin.Model).SamePlace(s.Pin) && c.May(s.Purpose, s.Pin.Provider)
	if s.Purpose == ForLogCheck {
		l, err := LoadLogCheckConfig(ctx, st)
		if err != nil {
			return err
		}
		if !same || !l.AI || l.Provider != s.Pin.Provider || !features.Enabled(ctx, st, logCheckFeature) {
			return errLogAIOff
		}
		return nil
	}
	if !same || !c.Ready() || c.Provider != s.Pin.Provider || !features.Enabled(ctx, st, "assistant") {
		return ErrAIOff
	}
	return nil
}

// Spend books the estimate in the same transaction as the check. If the panel ends during the call, the estimate stays.
func (s AISpender) Spend(ctx context.Context, estimate assistant.Usage) (func(context.Context, assistant.Usage) error, error) {
	month := AIMonth()
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := s.check(ctx, &store.Store{Queries: q}, estimate.Cost); err != nil {
			return err
		}
		return s.book(ctx, q, month, estimate)
	})
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, used assistant.Usage) error {
		difference := assistant.Usage{Input: used.Input - estimate.Input, Output: used.Output - estimate.Output, Cost: used.Cost - estimate.Cost}
		if err := s.book(ctx, s.Store.Queries, month, difference); err != nil {
			return err
		}
		c, err := LoadAIConfig(ctx, s.Store)
		if err != nil {
			return err
		}
		return s.withinBudget(ctx, s.Store, c.Budget*microPerCent, month, 0)
	}, nil
}

func (s AISpender) book(ctx context.Context, q *db.Queries, month string, u assistant.Usage) error {
	if err := q.AddAiUsage(ctx, db.AddAiUsageParams{Month: month, UserID: s.UserID, InputTokens: u.Input, OutputTokens: u.Output, CostMicro: u.Cost}); err != nil {
		return fmt.Errorf("record the AI usage: %w", err)
	}
	return nil
}

// withinBudget never lets the budget be passed: cost, the most that the next call can take, has to fit, too. The share of a person is only
// compared with what they used, so their last answer can go past it.
func (s AISpender) withinBudget(ctx context.Context, st *store.Store, budget int64, month string, cost int64) error {
	if s.Pin.Provider == OwnProvider {
		return nil
	}
	total, err := st.AiUsed(ctx, month)
	if err != nil {
		return fmt.Errorf("read the AI usage: %w", err)
	}
	if total.Cost >= budget {
		return errBudgetUsed
	}
	if total.Cost+cost > budget {
		return errBudgetLow
	}
	if s.Share <= 1 {
		return nil
	}
	own, err := st.AiCostBy(ctx, db.AiCostByParams{Month: month, UserID: s.UserID})
	if err != nil {
		return fmt.Errorf("read the AI usage: %w", err)
	}
	if own >= budget/s.Share {
		return errShareUsed
	}
	return nil
}
