import { keepPreviousData } from '@tanstack/svelte-query';
import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';
import type { Kind, Route } from './map.ts';
import { centreOf } from './world.ts';

export type Attacks = Schemas['Attacks'];
export type Country = Schemas['AttackCountry'];
export const PERIODS = [1, 24, 168] as const;
export type Period = (typeof PERIODS)[number];
export const KINDS: readonly Kind[] = ['ssh', 'panel', 'web'];

export const kindName = messages('security.attacks.kinds', { ssh: 'SSH sign-in', panel: 'Panel sign-in', web: 'Search for holes in websites' });

export const attacksOptions = (hours: Period) => ({
  queryKey: keys.attacks.of(hours), placeholderData: keepPreviousData,
  queryFn: ({ signal }: { signal: AbortSignal }) => ok(api.GET('/security/attacks', { params: { query: { hours } }, signal })),
});

export const attemptsOf = ({ ssh, panel, web }: Country) => ssh + panel + web;

/** What the map can show, the busiest first. An unknown country has no place on it. */
export const routesOf = (countries: readonly Country[]): Route[] =>
  countries.flatMap((country) => {
    const from = centreOf(country.code);
    return from ? KINDS.filter((kind) => country[kind] > 0).map((kind) => ({ from, kind, count: country[kind] })) : [];
  }).toSorted((a, b) => b.count - a.count);
