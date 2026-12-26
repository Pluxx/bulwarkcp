import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';

export type PanelPlan = Schemas['PanelBackupPlan'];
export type RebuildItem = Schemas['RebuildItem'];

export const panelBackupOptions = () => ({ queryKey: keys.panelBackup.plan, queryFn: () => ok(api.GET('/panel-backup')) });
/** Like validate.PanelBackupPassword in Go. */
export const isPanelPassword = (text: string) => [...text].length >= 12 && new TextEncoder().encode(text).length <= 512 && text === text.trim() && !/\p{Cc}/u.test(text);
/** Reads the target, which can take a while. */
export const panelSnapshotsOptions = () => ({ queryKey: keys.panelBackup.snapshots, queryFn: () => ok(api.GET('/panel-backup/snapshots')) });
/** Empty unless the panel came back from a backup on another server. */
export const rebuildOptions = () => ({ queryKey: keys.panelRebuild, queryFn: () => ok(api.GET('/panel-rebuild')) });

/** How far the list is, and what a click would do next. */
export function rebuildState(items: readonly RebuildItem[]) {
  const count = (state: RebuildItem['state']) => items.filter((item) => item.state === state).length;
  const [failed, waiting, running] = [count('failed'), count('waiting'), count('running')];
  return { settled: items.length - failed - waiting - running, failed, waiting, running: running > 0, open: failed + waiting };
}
