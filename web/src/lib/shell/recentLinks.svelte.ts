import { createQuery } from '@tanstack/svelte-query';
import { stacksOptions } from '#lib/features/docker/stack.ts';
import { sitesOptions } from '#lib/features/sites/queries.ts';
import { recentlyOpened } from '#lib/recent.svelte.ts';
import { allowed } from '#lib/session.svelte.ts';
import type { IconName } from '#lib/ui/icons.ts';

export type RecentLink = { id: string; href: string; title: string; icon: IconName };

/** Call it while a component starts. What is deleted or hidden from the person drops out. */
export function recentLinks(): () => RecentLink[] {
  const has = (kind: 'site' | 'stack') => recentlyOpened.list.some((one) => one.kind === kind);
  const sites = createQuery(() => ({ ...sitesOptions(), enabled: has('site') }));
  const stacks = createQuery(() => ({ ...stacksOptions(), enabled: has('stack') && allowed('listStacks') }));
  return () =>
    recentlyOpened.list.flatMap(({ kind, id }): RecentLink[] => {
      if (kind === 'site') {
        const site = sites.data?.find((one) => one.id === id);
        return site ? [{ id: `site-${id}`, href: `/sites/${id}`, title: site.domain, icon: 'globe' }] : [];
      }
      const stack = stacks.data?.find((one) => one.id === id);
      return stack ? [{ id: `stack-${id}`, href: `/docker/${id}`, title: stack.name, icon: 'docker' }] : [];
    });
}
