<script lang="ts">
  import EnvFields from '#lib/features/docker/EnvFields.svelte';
  import LimitFields from '#lib/features/docker/LimitFields.svelte';
  import { coresText, memoryText } from '#lib/features/docker/words.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Section from '#lib/ui/Section.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { RANGES, type AppConfig, type AppDraft } from './app.ts';
  import VolumeFields from './VolumeFields.svelte';

  const t = messages('apps.fields', {
    source: 'Where the app comes from', image: 'Prebuilt image', imageText: 'From a registry, ready to run', git: 'Git repository', gitText: 'Built on this server',
    imageName: 'Image', imageHelp: 'With a tag or a digest, for example ghcr.io/me/app:1.4.', registry: 'Sign in to a private registry', user: 'User name', password: 'Password or token', passwordKeep: 'One is stored. Leave this empty to keep it.', passwordHelp: 'Stored encrypted and never shown again.',
    repository: 'Repository', repositoryHelp: 'E.g. https://github.com/you/shop.git, or git@… for a private one', ref: 'Branch or tag', keyFirst: 'Private repository: add the deploy key before the first build', keyFirstHelp: 'The next page shows the key. The app is built when you say so.',
    port: 'Port', portHelp: 'The app listens here in its container, on all addresses.', health: 'Health check path', healthHelp: 'Has to answer with a status from 200 to 399. Only then visitors get a new version.',
    start: 'Start and variables', startNone: 'Command of the image, no variables', startSet: 'one variable|{count} variables', command: 'Start command', commandHelp: 'Arguments for the image, without a shell. Empty: the image’s own command.', env: 'Variables and secrets', envHelp: 'Stored encrypted. Values are never shown again.',
    data: 'Data', dataNone: 'No database, no volumes', database: 'PostgreSQL database', databaseShort: 'PostgreSQL', databaseHelp: 'Only this app can reach it. Its address is in the variable DATABASE_URL.', volumes: 'one volume|{count} volumes', readOnly: 'Read-only file system', readOnlyHelp: 'The app can write only to its volumes and to /tmp.',
    commands: 'Migration, backup and restore', commandsNone: 'No commands', commandsText: 'Each command runs in a container of its own with the variables of the app.', migrate: 'Migration', migrateHelp: 'Runs with the new version before it starts.', backup: 'Before a backup', backupHelp: 'For example to write a consistent copy into a volume.', restore: 'After a restore', restoreHelp: 'Runs once a backup has been restored.',
    limits: 'Limits', limitsText: '{memory} memory, {cpu}', build: 'Build', buildOwn: 'Dockerfile of the repository, or the panel’s own for Go', folder: 'Folder of the app', folderHelp: 'In the repository. Empty: all of it.', dockerfile: 'Dockerfile', dockerfileHelp: 'Below the folder. Empty: the one that is there, or the panel’s own for Go.', program: 'Go program', programHelp: 'For the panel’s own Dockerfile, for example ./cmd/server.', minutes: 'Longest build (minutes)', buildMemory: 'Memory for the build (MB)',
    web: 'Uploads and streaming', webText: 'Uploads up to {size}', webStreaming: 'Uploads up to {size}, streaming', upload: 'Largest upload (MB)', streaming: 'Pass answers on at once', streamingHelp: 'For server-sent events. WebSockets always work.',
    pause: 'With a volume or a migration, visitors see a maintenance page for a short time during each update.',
  });
  let { draft = $bindable(), error, passwordStored = false, keyFirst = $bindable(), stored = [] }: { draft: AppDraft; error: (field: string) => string | undefined; passwordStored?: boolean; /** Only for a new app: wait with the build until the Git host has the deploy key. */ keyFirst?: boolean; /** Volumes that hold data already. */ stored?: AppConfig['volumes'] } = $props();
  const SOURCES: [AppConfig['source'], IconName][] = [['image', 'download'], ['git', 'git-branch']];
  const uid = $props.id();
  const { config } = $derived(draft);
  const wrong = (...fields: string[]) => fields.some((field) => error(field));
  const variables = $derived(draft.env.filter(({ name }) => name).length);
  const data = $derived([config.database && t('databaseShort'), config.volumes.length && t('volumes', { count: config.volumes.length })].filter(Boolean).join(', '));
  const commands = $derived((['migrate', 'backup', 'restore'] as const).filter((name) => draft.commands[name].trim()).map((name) => t(name)).join(', '));
  const plain = { mono: true, autocomplete: 'off', autocapitalize: 'off', spellcheck: false } as const;
</script>

{#snippet amount(label: string, field: keyof typeof RANGES, get: () => number, set: (value: number) => void, help?: string)}
  <TextField {label} {help} type="number" step="1" min={RANGES[field][0]} max={RANGES[field][1]} inputmode="numeric" required bind:value={get, (value) => set(value as number)} error={error(field)} />
{/snippet}
{#snippet command(name: keyof AppDraft['commands'], label: string, help: string)}
  <TextField {label} {help} {...plain} bind:value={draft.commands[name]} error={error(`commands.${name}`)} />
{/snippet}

<div class="card grid gap-4 p-4">
  <fieldset>
    <legend class="label">{t('source')}</legend>
    <div class="grid gap-2 sm:grid-cols-2">
      {#each SOURCES as [source, icon] (source)}
        <label class="choice">
          <input type="radio" class="checkbox mt-0.5" name="{uid}-source" value={source} bind:group={draft.config.source} aria-labelledby="{uid}-{source}" aria-describedby="{uid}-{source}-text" />
          <span class="min-w-0 flex-1"><span id="{uid}-{source}" class="block text-[13px] font-medium">{t(source)}</span><span id="{uid}-{source}-text" class="help mt-0 block">{t(`${source}Text`)}</span></span>
          <Icon name={icon} class="mt-0.5 text-muted" />
        </label>
      {/each}
    </div>
  </fieldset>
  {#if config.source === 'image'}
    <TextField label={t('imageName')} help={t('imageHelp')} {...plain} maxlength={500} required bind:value={draft.config.image} error={error('image')} />
    <details class="group" open={wrong('registry_user', 'registry_password') || undefined}>
      <summary class="link w-fit cursor-pointer py-0.5 text-[13px]">{t('registry')}</summary>
      <div class="mt-3 grid items-start gap-4 sm:grid-cols-2">
        <TextField label={t('user')} {...plain} maxlength={128} bind:value={draft.config.registry_user} error={error('registry_user')} />
        <PasswordField label={t('password')} help={passwordStored ? t('passwordKeep') : t('passwordHelp')} name="registry-password" autocomplete="off" required={false} bind:value={draft.registry_password} error={error('registry_password')} />
      </div>
    </details>
  {:else}
    <div class="grid items-start gap-4 sm:grid-cols-[2fr_1fr]">
      <TextField label={t('repository')} help={t('repositoryHelp')} {...plain} maxlength={500} required bind:value={draft.repository} error={error('repository')} />
      <TextField label={t('ref')} {...plain} maxlength={200} required bind:value={draft.ref} error={error('ref')} />
    </div>
    {#if keyFirst !== undefined}<Checkbox label={t('keyFirst')} help={t('keyFirstHelp')} bind:checked={() => Boolean(keyFirst), (value) => (keyFirst = value)} />{/if}
  {/if}
  <div class="grid items-start gap-4 sm:grid-cols-2">
    {@render amount(t('port'), 'port', () => config.port, (value) => (draft.config.port = value), t('portHelp'))}
    <TextField label={t('health')} help={t('healthHelp')} {...plain} maxlength={200} required bind:value={draft.config.health_path} error={error('health_path')} />
  </div>
  <p class="flex items-start gap-2 text-[13px] text-muted"><Icon name="info" class="mt-0.5" />{t('pause')}</p>
</div>

<Section folded title={t('start')} text={[draft.commands.start.trim(), variables && t('startSet', { count: variables })].filter(Boolean).join(', ') || t('startNone')} reveal={wrong('env', 'commands.start')}>
  <div class="grid gap-5 p-4">
    {@render command('start', t('command'), t('commandHelp'))}
    <EnvFields title={t('env')} help={t('envHelp')} bind:env={draft.env} error={error('env')} />
  </div>
</Section>
<Section folded title={t('data')} text={data || t('dataNone')} reveal={wrong('volumes', 'database')}>
  <div class="grid gap-5 p-4">
    <Checkbox label={t('database')} help={t('databaseHelp')} bind:checked={draft.config.database} />
    <VolumeFields {stored} bind:volumes={draft.config.volumes} error={error('volumes')} />
    <Checkbox label={t('readOnly')} help={t('readOnlyHelp')} bind:checked={draft.config.read_only} />
  </div>
</Section>
<Section folded title={t('commands')} text={commands || t('commandsNone')} reveal={wrong('commands.migrate', 'commands.backup', 'commands.restore')}>
  <div class="grid gap-4 p-4">
    <p class="text-[13px] text-muted">{t('commandsText')}</p>
    {@render command('migrate', t('migrate'), t('migrateHelp'))}
    {@render command('backup', t('backup'), t('backupHelp'))}
    {@render command('restore', t('restore'), t('restoreHelp'))}
  </div>
</Section>
<Section folded title={t('limits')} text={t('limitsText', { memory: memoryText(config.limits.memory_mb ?? 0), cpu: coresText(config.limits.cpu_percent ?? 0) })} reveal={wrong('limits')}>
  <div class="p-4"><LimitFields bare bind:limits={draft.config.limits} error={error('limits')} /></div>
</Section>
{#if config.source === 'git'}
  <Section folded title={t('build')} text={config.dockerfile.trim() || t('buildOwn')} reveal={wrong('folder', 'dockerfile', 'package', 'build.minutes', 'build.memory_mb')}>
    <div class="grid items-start gap-4 p-4 sm:grid-cols-2">
      <TextField label={t('folder')} help={t('folderHelp')} {...plain} maxlength={200} bind:value={draft.config.folder} error={error('folder')} />
      <TextField label={t('dockerfile')} help={t('dockerfileHelp')} {...plain} maxlength={200} bind:value={draft.config.dockerfile} error={error('dockerfile')} />
      <div class="sm:col-span-2"><TextField label={t('program')} help={t('programHelp')} {...plain} maxlength={200} bind:value={draft.config.package} error={error('package')} /></div>
      {@render amount(t('minutes'), 'build.minutes', () => config.build.minutes, (value) => (draft.config.build.minutes = value))}
      {@render amount(t('buildMemory'), 'build.memory_mb', () => config.build.memory_mb, (value) => (draft.config.build.memory_mb = value))}
    </div>
  </Section>
{/if}
<Section folded title={t('web')} text={t(config.streaming ? 'webStreaming' : 'webText', { size: memoryText(config.upload_mb ?? 0) })} reveal={wrong('upload_mb')}>
  <div class="grid gap-4 p-4">
    <div class="max-w-xs">{@render amount(t('upload'), 'upload_mb', () => config.upload_mb, (value) => (draft.config.upload_mb = value))}</div>
    <Checkbox label={t('streaming')} help={t('streamingHelp')} bind:checked={draft.config.streaming} />
  </div>
</Section>
