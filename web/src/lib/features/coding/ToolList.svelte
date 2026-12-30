<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import { isReady, type Tool } from './queries.ts';

  const t = messages('coding.tools', {
    title: 'Programs', makers: 'From model makers', any: 'For any model', text: 'Install only what you use. You sign in inside a console, with your own account.', install: 'Install', update: 'Look for an update', remove: 'Remove', working: 'Working…',
    of: '{action}: {name}', version: 'Version {version}', missing: 'Not installed', size: '{disk} of disk, {memory} of memory at its start', license: 'Licence: {license}', proprietary: 'proprietary, its terms are those of the vendor',
    data: 'What it reads goes to {vendor}.', dataChoice: 'What it reads goes to the AI provider that you choose in it.', removeTitle: 'Remove {name}?', removeText: 'Its consoles end. Projects, sign-ins and conversations stay in the workspaces.',
  });
  let { tools }: { tools: Tool[] } = $props();
  /** These two names alone don't tell whose they are. */
  const fullName = ({ id, name, vendor }: Tool) => (['codex', 'antigravity'].includes(id) ? `${vendor} ${name}` : name);
  const groups = $derived([
    { id: 'makers', title: t('makers'), tools: tools.filter((tool) => !tool.builtin && !tool.any_model) },
    { id: 'any', title: t('any'), tools: tools.filter((tool) => !tool.builtin && tool.any_model) },
  ]);
  const MIB = 1024 ** 2;
  const busy = new SvelteSet<string>();

  async function change(tool: Tool, remove: boolean) {
    if (remove && !(await confirmAction({ title: t('removeTitle', { name: fullName(tool) }), body: t('removeText'), action: t('remove'), danger: true }))) return;
    busy.add(tool.id);
    const params = { params: { path: { tool: tool.id } } };
    await attempt(async () => jobOver(await startJob(ok(remove ? api.DELETE('/coding/tools/{tool}', params) : api.PUT('/coding/tools/{tool}', params)), { log: remove ? false : 'window' })));
    busy.delete(tool.id);
  }
</script>

{#snippet button(tool: Tool, action: string, icon: 'download' | 'refresh' | 'trash', remove = false)}
  <button type="button" class="btn btn-sm" disabled={busy.has(tool.id)} aria-label={t('of', { action, name: fullName(tool) })} onclick={() => change(tool, remove)}><Icon name={icon} />{action}</button>
{/snippet}

<section class="grid gap-3" aria-labelledby="coding-tools">
  <div>
    <h2 id="coding-tools" class="text-[15px] font-semibold">{t('title')}</h2>
    <p class="text-[13px] text-muted">{t('text')}</p>
  </div>
  {#each groups as group (group.id)}
    <h3 id="coding-{group.id}" class="text-[13px] font-semibold">{group.title}</h3>
    <ul aria-labelledby="coding-{group.id}" class="card divide-y divide-border">
      {#each group.tools as tool (tool.id)}
        <li class="flex flex-wrap items-start gap-x-4 gap-y-2 px-4 py-3">
          <div class="min-w-0 flex-1 basis-64">
            <h4 class="text-[13px] font-medium">{fullName(tool)} <span class="font-normal text-muted">{busy.has(tool.id) ? t('working') : isReady(tool) ? t('version', { version: tool.version }) : t('missing')}</span></h4>
            <p class="text-xs text-muted">{t('size', { disk: bytes(tool.disk_mb * MIB), memory: bytes(tool.memory_mb * MIB) })}. {tool.any_model ? t('dataChoice') : t('data', { vendor: tool.vendor })}</p>
            <p class="text-xs text-subtle">{t('license', { license: tool.license === 'proprietary' ? t('proprietary') : tool.license })}</p>
          </div>
          <div class="flex flex-wrap gap-2">
            {#if isReady(tool)}{@render button(tool, t('update'), 'refresh')}{@render button(tool, t('remove'), 'trash', true)}{:else}{@render button(tool, t('install'), 'download')}{/if}
          </div>
        </li>
      {/each}
    </ul>
  {/each}
</section>
