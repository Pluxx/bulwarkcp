package jobs

import (
	"context"

	"bulwarkcp/internal/store/db"
)

// Modules add their part of creating and deleting a site here, from an init function.
var (
	afterCreate  []func(ctx context.Context, r *Run, site db.Site, a SiteCreateArgs) error
	duringPurge  []func(ctx context.Context, r *Run, site db.Site) error
	afterRestore []func(ctx context.Context, r *Run, site db.Site) error
)
