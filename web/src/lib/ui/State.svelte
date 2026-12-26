<script lang="ts" module>
  import { messages } from '#lib/i18n/index.ts';
  import type { IconName } from './icons.ts';

  const names = messages('state', {
    active: 'Active', running: 'Running', done: 'Done', up: 'Up', valid: 'Valid', ok: 'OK', enabled: 'On', healthy: 'Healthy', applied: 'Applied', approved: 'Approved',
    pending: 'Pending', queued: 'Waiting', starting: 'Starting', stopping: 'Stopping', creating: 'Creating',
    expiring: 'Expires soon', warning: 'Warning', suspended: 'Suspended', paused: 'Paused',
    failed: 'Failed', expired: 'Expired', down: 'Down', critical: 'Critical', error: 'Error', unhealthy: 'Unhealthy', rejected: 'Rejected',
    info: 'Info', unknown: 'Unknown', none: 'None', disabled: 'Off', stopped: 'Stopped', exited: 'Exited', inactive: 'Inactive', canceled: 'Cancelled', trashed: 'In trash', undone: 'Undone',
  });
  type Tone = 'success' | 'warning' | 'danger' | 'info' | '';
  const GROUPS: [Tone, IconName, string[]][] = [
    ['success', 'check', ['active', 'done', 'up', 'valid', 'ok', 'enabled', 'healthy', 'applied', 'approved']],
    ['info', 'play', ['running']],
    ['info', 'info', ['info']],
    ['', 'circle-dashed', ['pending', 'queued', 'starting', 'stopping', 'creating']],
    ['warning', 'triangle-alert', ['expiring', 'warning']],
    ['warning', 'pause', ['suspended', 'paused']],
    ['danger', 'x', ['failed', 'expired', 'down', 'critical', 'error', 'unhealthy', 'rejected']],
    ['', 'minus', ['none', 'disabled', 'stopped', 'exited', 'inactive', 'canceled', 'undone', 'unknown']],
    ['', 'trash', ['trashed']],
  ];
  const LOOK = new Map(GROUPS.flatMap(([tone, icon, states]) => states.map((state) => [state, { tone, icon }] as const)));
  /** For a box that shows the state as its colour: the sign and the word have to be in it, too. */
  export const stateLook = (state: string) => ({ tone: '' as Tone, icon: 'minus' as IconName, ...LOOK.get(state), word: LOOK.has(state) ? names(state as 'ok') : state });
</script>

<script lang="ts">
  import Icon from './Icon.svelte';

  /** State of anything as word, sign and colour. Unknown states show as they are; `label` replaces the word, `good` marks "running" as a goal. */
  let { state, label, good = false }: { state: string; label?: string; good?: boolean } = $props();
  const look = $derived((good && state === 'running' ? LOOK.get('active') : LOOK.get(state)) ?? { tone: '' as Tone, icon: 'minus' as IconName });
  const text = $derived(label ?? (LOOK.has(state) ? names(state as 'ok') : state));
</script>

<span class="badge {look.tone && `badge-${look.tone}`}"><Icon name={look.icon} />{text}</span>
