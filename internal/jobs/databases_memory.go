package jobs

import (
	"context"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

// DatabaseMemorySetting holds the profile that a database server runs with. Missing means small.
func DatabaseMemorySetting(engine string) string { return "db_memory_" + engine }

type DatabaseMemoryArgs struct{ Engine, Profile string }

func DatabaseMemorySpec(a DatabaseMemoryArgs) Spec {
	return Spec{Kind: "database.memory", Title: "Change the memory of the database server", Lock: SystemLock, Args: a}
}

func init() {
	Handle("database.memory", func(ctx context.Context, r *Run, a DatabaseMemoryArgs) error {
		out, err := r.Agent.DBMemory(ctx, ops.DBMemoryIn{Engine: a.Engine, Profile: a.Profile}) // goes back by itself when it fails
		if err != nil {
			return err
		}
		r.Printf("The database server keeps up to %d MB of its data in memory", out.MB)
		return r.Store.SetSetting(context.WithoutCancel(ctx), db.SetSettingParams{Key: DatabaseMemorySetting(a.Engine), Value: a.Profile})
	})
}
