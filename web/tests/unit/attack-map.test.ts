import { existsSync } from 'node:fs';
import { describe, expect, test } from 'vitest';
import { countryName, findCountries, isCountry } from '#lib/features/firewall/countries.ts';
import { routesOf } from '#lib/features/security/attacks/attacks.ts';
import { curveBetween, dotsOf, pick, placeAt, pointOn, project } from '#lib/features/security/attacks/map.ts';
import { centreOf, landSquares } from '#lib/features/security/attacks/world.ts';
import { flagFile } from '../../scripts/flags.mjs';

const size = { width: 720, height: 288 };
const frankfurt = { lat: 50.11, lon: 8.68 };

describe('projection', () => {
  test('puts the corners of the map at its edges', () => {
    expect([project({ lat: 84, lon: -180 }, size), project({ lat: -60, lon: 180 }, size), project({ lat: 0, lon: 0 }, size)]).toEqual([[0, 0], [720, 288], [360, 168]]);
  });
  test('finds the place of a point again', () => expect(placeAt(project(frankfurt, size), size)).toEqual(frankfurt));
  test('stays on the map', () => expect(placeAt([-5, 999], size)).toEqual({ lat: -60, lon: -180 }));
});

describe('curve', () => {
  const [from, to] = [[100, 200], [500, 120]] as const;
  test('runs from the attacker to the server and rises on the way', () => {
    const curve = curveBetween(from, to, 'ssh');
    expect([pointOn(curve, 0), pointOn(curve, 1)]).toEqual([from, to]);
    expect(pointOn(curve, 0.5)[0]).toBe(300);
    expect(pointOn(curve, 0.5)[1]).toBeLessThan(120);
  });
  test('has another height for each kind and never leaves the top', () => {
    expect(new Set((['ssh', 'panel', 'web'] as const).map((kind) => curveBetween(from, to, kind).bend[1])).size).toBe(3);
    expect(curveBetween([0, 5], [700, 5], 'web').bend[1]).toBe(4);
  });
  test('is a point for attacks from the place of the server', () => expect(pointOn(curveBetween(to, to, 'ssh'), 1)).toEqual(to));
});

test('busy routes are picked more often, the others too', () => {
  const routes = [{ from: frankfurt, kind: 'ssh' as const, count: 900 }, { from: frankfurt, kind: 'web' as const, count: 100 }];
  expect([0, 0.74, 0.76, 1].map((random) => pick(routes, random)?.kind)).toEqual(['ssh', 'ssh', 'web', 'web']);
  expect(pick([], 0.5)).toBeUndefined();
});

test('routes: one for each kind, the busiest first, none from an unknown country', () => {
  const routes = routesOf([{ code: 'NL', ssh: 5, panel: 0, web: 9 }, { code: '', ssh: 70, panel: 0, web: 0 }, { code: 'BR', ssh: 7, panel: 0, web: 0 }]);
  const texts = (list: typeof routes) => list.map(({ kind, count }) => `${kind} ${count}`);
  expect(texts(routes)).toEqual(['web 9', 'ssh 7', 'ssh 5']);
  expect(texts(dotsOf(routes)), 'one dot for each country').toEqual(['web 14', 'ssh 7']);
});

test('every country has a place, a flag and a name', () => {
  const codes = findCountries('').map(({ code }) => code);
  expect(codes.length).toBeGreaterThan(230);
  expect(codes.filter((code) => !centreOf(code) || !existsSync(flagFile(code)) || countryName(code) === code)).toEqual([]);
  expect([isCountry('DE'), isCountry(''), isCountry('ZZ')]).toEqual([true, false, false]);
});

test('there is land below Frankfurt and none in the Atlantic', () => {
  const squares = new Set(landSquares().map(([column, row]) => `${column} ${row}`));
  const at = (lat: number, lon: number) => squares.has(`${Math.floor((lon + 180) / 2)} ${Math.floor((84 - lat) / 2)}`);
  expect([at(50.11, 8.68), at(30, -40)]).toEqual([true, false]);
});
