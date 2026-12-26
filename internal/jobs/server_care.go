package jobs

import (
	"context"
	"errors"
	"fmt"

	"bulwarkcp/internal/agent/ops"
)

// ClockSpec switches on what sets the clock. The time zone stays.
func ClockSpec() Spec {
	return Spec{Kind: "system.clock", Title: "Set the clock over the network", Lock: SystemLock, Args: struct{}{}}
}

func SwapSpec(sizeMB int) Spec {
	title := "Set up the swap file"
	if sizeMB == 0 {
		title = "Remove the swap file"
	}
	return Spec{Kind: "system.swap", Title: title, Lock: SystemLock, Args: ops.SwapSetIn{SizeMB: sizeMB}}
}

func syncClock(ctx context.Context, r *Run, _ struct{}) error {
	if _, err := r.Agent.TimeSet(ctx, ops.TimeSetIn{Sync: true}); err != nil {
		return err
	}
	return systemChanged(ctx, r)
}

func setSwap(ctx context.Context, r *Run, a ops.SwapSetIn) error {
	_, err := r.Agent.SwapSet(ctx, a)
	if err == nil && a.SizeMB > 0 {
		r.Result = fmt.Sprintf("The swap file has %d MB", a.SizeMB)
	}
	return errors.Join(err, systemChanged(context.WithoutCancel(ctx), r))
}

func init() {
	Handle("system.clock", syncClock)
	Handle("system.swap", setSwap)
}
