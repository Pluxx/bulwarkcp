# Web UI

Static Svelte 5 app, embedded in `bulwarkcp-api`. Look: [DESIGN.md](../DESIGN.md). All commands in the container: `bin/dev bash -c 'cd web && …'`.

| Command | Does |
|---|---|
| `pnpm gen` | API types and roles from `spec/api/openapi.yaml`, icon sprite from `scripts/icons.txt` |
| `pnpm check`, `pnpm test`, `pnpm size` | types, unit tests, size budget (needs a build) |
| `pnpm build`, `pnpm build:embed` | `web/build`; also copied to `internal/webui/dist` for `go build` |
| `pnpm dev --host 0.0.0.0` | dev server with the mock API |
| `pnpm serve 4173` | the build with the mock API and the real CSP (both need a published port: `docker run -p`, see `bin/dev`) |
| `pnpm e2e` | browser tests against the build; needs browsers: run in `mcr.microsoft.com/playwright:v<version of @playwright/test>-noble` |

Mock API (`mock/`): any password except `wrong`, code `123456`. `/api/__mock?state=setup|anonymous|enroll|full&role=viewer&features=none`
starts over with that state. A new GET operation needs a fixture in `mock/handlers.ts`; a test compares it with the spec.

## Where things are
- `src/routes/(app)/<section>/` routes, thin. `src/lib/features/<section>/` their components, queries and pure logic.
- `src/lib/ui/` components without knowledge of the API. Look here before writing markup.
- `src/lib/*.ts` session, query keys, events, jobs, dialogs. `src/lib/shell/` frame and navigation (`nav.ts`).

## A new page
1. Create `src/routes/(app)/<section>/+page.svelte`: `<PageHeader title icon parents>` then `<Page>`.
2. Query: `createQuery(() => ({ queryKey: keys.x.list, queryFn: () => ok(api.GET('/x')) }))` and `<Load {query}>` for loading, error, data.
   Behind a feature add `enabled: feature('x')`. New key in `lib/keys.ts`, new event in `lib/events/invalidate.ts`. Never poll.
3. Texts: `const t = messages('section.part', { … })` in the component. No text outside a catalog.
4. Change: `const form = new Form(async () => { … ok(api.POST(…)) }, ['field'])`. Answers with a job: `await startJob(ok(api.…))`.
   Identity checks and CSRF happen in the client; a declined dialog throws `CancelledError`, which forms and `toastError` ignore.
5. Show an action only if `allowed('operationId')`; it knows role and feature. `can(role)` and `feature(name)` for the rest.
6. Destructive: `if (!(await confirmAction({ title, body, action, danger: true, typed: name }))) return;`
7. Add the path to `PAGES` in `tests/e2e/pages.spec.ts`: axe in both themes, 360 px.

## Svelte 5 in short
- `let x = $state(0)`; big or replaced data `$state.raw`. `const y = $derived(x * 2)`; with statements `$derived.by(() => …)`.
- `let { a, b = 1, value = $bindable(), children }: Props = $props()`. `{@render children()}`, `{#snippet row(item)}…{/snippet}`.
- `onclick={…}`, not `on:click`. Callback props instead of `createEventDispatcher`. `{const x = $derived(…)}` inside blocks, not `{@const}`.
- `$effect` only for the outside world (DOM, timers, events) and return its cleanup. Never to compute state.
- DOM access: `{@attach (node) => { …; return cleanup }}`. Runes outside components need `.svelte.ts`.
- Imports: `#lib/…` with file extension (`#lib/api/client.ts`), not `$lib`.

## Never
`{@html}`, `style="…"` (use `style:top={…}`), inline scripts, `data:` URLs, requests to other hosts, polling, unbounded lists.
