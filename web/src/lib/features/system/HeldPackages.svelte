<script lang="ts" module>
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';

  export const holdWords = messages('system.held', {
    title: 'Packages that stay at their version', text: 'They get no updates, security updates included.', held: 'Held', hold: 'Hold', holdOf: 'Hold {name} at its version', release: 'Allow updates', releaseOf: 'Allow updates of {name}',
    confirm: 'Hold {name} at its version?', body: 'It gets no more updates until you allow them again, security updates included.', action: 'Hold this version',
  });
  /** Asks before a package is left without security updates. */
  export async function holdPackage(name: string, held: boolean): Promise<void> {
    if (held && !(await confirmAction({ title: holdWords('confirm', { name }), body: holdWords('body'), action: holdWords('action') }))) return;
    await attempt(async () => {
      await ok(api.PUT('/system/packages/held', { body: { name, held } }));
      await Promise.all([keys.system.held, keys.system.packages].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
    });
  }
</script>

<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { allowed } from '#lib/session.svelte.ts';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Section from '#lib/ui/Section.svelte';

  const query = createQuery(() => ({ queryKey: keys.system.held, queryFn: () => ok(api.GET('/system/packages/held')), enabled: allowed('listHeldPackages') }));
</script>

{#if query.isError}<div class="card"><ErrorState error={query.error} retry={() => query.refetch()} /></div>
{:else if query.data?.names.length}
  <Section title={holdWords('title')} text={holdWords('text')}>
    <ul class="divide-y divide-border border-t border-border">
      {#each query.data.names as name (name)}
        <li class="flex items-center gap-3 px-4 py-2 text-[13px]">
          <span class="min-w-0 flex-1 font-medium break-all">{name}</span>
          {#if allowed('holdPackage')}<button type="button" class="btn btn-sm" aria-label={holdWords('releaseOf', { name })} onclick={() => holdPackage(name, false)}>{holdWords('release')}</button>{/if}
        </li>
      {/each}
    </ul>
  </Section>
{/if}
