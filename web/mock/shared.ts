import type { World } from './world.ts';

export const MIB = 1024 ** 2;
export const DAY = 86_400;

/** Something that each world has for itself, made when it is first asked for. */
export function perWorld<T>(make: (world: World) => T) {
  const kept = new WeakMap<World, T>();
  return {
    get: (world: World): T => kept.get(world) ?? kept.set(world, make(world)).get(world)!,
    set: (world: World, value: T): void => void kept.set(world, value),
  };
}
