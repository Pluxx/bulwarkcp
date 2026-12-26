# How to add a module to the API and the worker

Good to read first: `internal/api/server.go`, `internal/api/sites.go` (reference handlers), `internal/jobs/{jobs,schedule,sites}.go` (reference jobs),
`internal/siteconf`, `docs/contracts.md`, `spec/agent/ops.yaml`, the paths of your module in `spec/api/openapi.yaml`, the tables in
`spec/db/migrations/00001_init.sql`.

- **Handlers** are in `internal/api/<module>.go`. Role, site access, reauth, CSRF, feature switch and audit already
  happen in `authorize`; don't repeat them. Exception: a resource named by its own ID (`/databases/{id}`, `/certificates/{id}` ...) that
  belongs to a site needs `who(ctx).CanSite(...)`, else return `errNotFound`. Lists filter the same way.
- **Errors for people:** `problem()`, `badInput(field, …)`, `errNotFound`: one sentence that says what to do. Other errors become a 500 and only reach the log.
- **Slow or changing work is a job:** `s.enqueue(ctx, jobs.Spec{…})`, handled in `internal/jobs/<module>.go` with
  `jobs.Handle("module.verb", fn)` in `init`. Reads through the agent may run directly in the handler.
- **Everything touching one site** uses `Lock: jobs.SiteLock(id)`. Server-wide work uses `Lock: "system"`.
- **Order:** DB row with state `pending`, job, agent, final state. A failed job leaves a state the user can retry or delete.
- **A change of the site's desired state** (env, logins, certificate) goes to the DB, then a `site.apply` job through `s.applySite`.
- **Secrets:** `s.Box.Seal("<table>:<id or name>:<field>", …)`; never in job titles, results, logs, audit notes or responses other than
  the one endpoint made for showing them.
- **Site creation and deletion:** append to `afterCreate` / `duringPurge` in `internal/jobs/sites_after.go` from your own file's `init`.
- **Background work:** `jobs.Every(...)`, returning at once when the feature is off (`features.Enabled`). No goroutines of your own.
- **Hours and days that people chose:** `clock.Now()` instead of `time.Now()`. Go reads the time zone only when a program starts.
- **Live updates:** `events.Publish`; admin-only data gets `AdminOnly: true`, site data gets `SiteID`.
- **SQL** only in `spec/db/queries/<module>.sql`, then `bin/dev sqlc generate -f spec/db/sqlc.yaml`.
- **Memory:** stream files and logs, `LIMIT` every query that can grow, no caches without a bound.
- **Tests:** use `newTestAPI`, `as(role, sites…)`, `want(…)` from `api_test.go`. For the agent, start an HTTP or socket fake as in
  `internal/agent/ops`. Test behaviour that can break: access to foreign sites, validation, state after a failed job. Not getters.
- **Generated code** comes from `openapi.yaml`, `ops.yaml` and the queries: change those and run `bin/dev task gen`. A released migration never changes.
- **Check:** `bin/dev go vet ./internal/api ./internal/jobs`, `bin/dev go test ./internal/api ./internal/jobs`,
  `bin/dev golangci-lint run ./internal/api/... ./internal/jobs/...`.
