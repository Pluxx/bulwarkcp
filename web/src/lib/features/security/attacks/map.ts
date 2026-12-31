import { COLUMNS, landSquares, ROWS, type Place } from './world.ts';

/** The map is a plain grid of degrees, without the empty ice at both ends. */
const NORTH = 84;
const SOUTH = -60;
export const LIMITS = { lat: [SOUTH, NORTH], lon: [-180, 180] } as const;

export type Point = readonly [x: number, y: number];
type Size = { width: number; height: number };
export type Kind = 'ssh' | 'panel' | 'web';
/** Attempts of one kind from one country. */
export type Route = { from: Place; kind: Kind; count: number };

export const project = ({ lat, lon }: Place, { width, height }: Size): Point => [((lon + 180) / 360) * width, ((NORTH - lat) / (NORTH - SOUTH)) * height];

const within = (value: number, [low, high]: readonly [number, number]) => Math.round(Math.min(high, Math.max(low, value)) * 100) / 100;
/** The place under a point, never outside of the map. */
export const placeAt = ([x, y]: Point, { width, height }: Size): Place => ({ lat: within(NORTH - (y / height) * (NORTH - SOUTH), LIMITS.lat), lon: within((x / width) * 360 - 180, LIMITS.lon) });

export type Curve = { from: Point; bend: Point; to: Point; length: number };
/** Every kind has its own height, so that curves from the same country don't cover each other. */
const LIFT: Record<Kind, number> = { ssh: 0.28, panel: 0.2, web: 0.36 };
export function curveBetween(from: Point, to: Point, kind: Kind): Curve {
  const length = Math.hypot(to[0] - from[0], to[1] - from[1]);
  return { from, to, length, bend: [(from[0] + to[0]) / 2, Math.max(4, Math.min(from[1], to[1]) - length * LIFT[kind])] };
}
/** `part` runs from 0 to 1. */
export function pointOn({ from, bend, to }: Curve, part: number): Point {
  const rest = 1 - part;
  const mix = (axis: 0 | 1) => rest * rest * from[axis] + 2 * rest * part * bend[axis] + part * part * to[axis];
  return [mix(0), mix(1)];
}

/** Busy routes come more often. By the root of their counts, else one country would hide all others. `random` is from 0 to 1. */
export function pick(routes: readonly Route[], random: number): Route | undefined {
  let rest = random * routes.reduce((sum, { count }) => sum + Math.sqrt(count), 0);
  return routes.find(({ count }) => (rest -= Math.sqrt(count)) < 0) ?? routes.at(-1);
}

/** One dot for each country: all its attempts, in the colour of the most frequent kind. `routes` has the busiest first. */
export function dotsOf(routes: readonly Route[]): Route[] {
  const dots = new Map<Place, Route>();
  for (const route of routes) dots.set(route.from, { ...(dots.get(route.from) ?? route), count: (dots.get(route.from)?.count ?? 0) + route.count });
  return [...dots.values()].toSorted((a, b) => b.count - a.count);
}

/** What to draw. Without a home there is nowhere for curves to end. */
export type Scene = { routes: readonly Route[]; home: Place | undefined; paused: boolean; onpick: ((place: Place) => void) | undefined };
export type AttackMap = { show: (scene: Scene) => void; repaint: () => void; destroy: () => void };

type Flight = Curve & { colour: string; done: number; duration: number };
const MAX_FLIGHTS = 8;
/** A still picture shows the busiest; more would only cover the map. */
const MAX_STILL = 40;
const FRAME_MS = 32;
/** After its arrival a curve fades and a ring spreads around the server. */
const FADE_SPEED = 2.2;
const COLOURS = { ssh: '--o-mark', panel: '--o-warning', web: '--o-fg', land: '--o-land' } as const;
const FULL_TURN = Math.PI * 2;

/** Draws on two canvases inside `host`: the land with the countries below, the curves above. Nothing runs while nobody can see it. */
export function createAttackMap(host: HTMLElement): AttackMap {
  const canvas = () => {
    const made = host.appendChild(document.createElement('canvas'));
    made.className = 'absolute inset-0 size-full';
    return made;
  };
  const ground = canvas().getContext('2d')!;
  const sky = canvas().getContext('2d')!;
  const colours = { ssh: '', panel: '', web: '', land: '' };
  let size: Size = { width: 0, height: 0 };
  let scene: Scene = { routes: [], home: undefined, paused: true, onpick: undefined };
  let flights: Flight[] = [];
  let seen = false;
  let frame = 0;
  let last = 0;
  let next = 0;

  function dot(on: CanvasRenderingContext2D, [x, y]: Point, radius: number) {
    on.beginPath();
    on.arc(x, y, radius, 0, FULL_TURN);
  }

  function fit(on: CanvasRenderingContext2D) {
    const density = Math.min(devicePixelRatio || 1, 2);
    on.canvas.width = size.width * density;
    on.canvas.height = size.height * density;
    on.setTransform(density, 0, 0, density, 0, 0);
  }

  function drawGround() {
    fit(ground);
    const square = size.width / COLUMNS;
    const radius = Math.max(0.7, square * 0.34);
    ground.fillStyle = colours.land;
    ground.beginPath();
    for (const [column, row] of landSquares()) {
      const [x, y] = [(column + 0.5) * square, ((row + 0.5) * size.height) / ROWS];
      ground.moveTo(x + radius, y);
      ground.arc(x, y, radius, 0, FULL_TURN);
    }
    ground.fill();
    const countries = dotsOf(scene.routes);
    const most = Math.max(...countries.map(({ count }) => count));
    // The busiest last, so that it lies on top.
    for (const { from, kind, count } of countries.toReversed()) {
      const at = project(from, size);
      ground.fillStyle = colours[kind];
      ground.globalAlpha = 0.22;
      dot(ground, at, square * (1.5 + 3.5 * Math.sqrt(count / most)));
      ground.fill();
      ground.globalAlpha = 1;
      dot(ground, at, Math.max(2, square * 0.6));
      ground.fill();
    }
  }

  function trace(curve: Curve, from: number, to: number, steps: number) {
    sky.beginPath();
    sky.moveTo(...pointOn(curve, from));
    for (let i = 1; i <= steps; i++) sky.lineTo(...pointOn(curve, from + ((to - from) * i) / steps));
    sky.stroke();
  }

  function drawStill(home: Point) {
    sky.lineWidth = 1.4;
    sky.globalAlpha = 0.6;
    for (const { from, kind } of scene.routes.slice(0, MAX_STILL)) {
      sky.strokeStyle = colours[kind];
      trace(curveBetween(project(from, size), home, kind), 0, 1, 40);
    }
  }

  function drawFlight(flight: Flight, home: Point) {
    const way = Math.min(1, flight.done);
    const head = way * way * (3 - 2 * way);
    const fading = Math.max(0, flight.done - 1) * FADE_SPEED;
    sky.strokeStyle = sky.fillStyle = flight.colour;
    sky.globalAlpha = 0.16 * Math.max(0, 1 - fading);
    sky.lineWidth = 1;
    trace(flight, 0, head, 28);
    if (flight.done >= 1) {
      sky.globalAlpha = Math.max(0, 0.7 * (1 - fading));
      sky.lineWidth = 1.5;
      dot(sky, home, 4 + fading * 16);
      return sky.stroke();
    }
    const tail = Math.max(0, head - 0.38);
    for (let i = 0; i < 4; i++) {
      sky.globalAlpha = 0.2 + 0.22 * i;
      sky.lineWidth = 1 + 0.5 * i;
      trace(flight, tail + ((head - tail) * i) / 4, head, 8);
    }
    sky.globalAlpha = 1;
    dot(sky, pointOn(flight, head), 2.6);
    sky.fill();
  }

  function drawSky() {
    sky.clearRect(0, 0, size.width, size.height);
    if (!scene.home) return;
    const home = project(scene.home, size);
    sky.lineCap = 'round';
    if (scene.paused) drawStill(home);
    else for (const flight of flights) drawFlight(flight, home);
    sky.globalAlpha = 1;
    sky.fillStyle = sky.strokeStyle = colours.web;
    sky.lineWidth = 1;
    dot(sky, home, 4);
    sky.fill();
    dot(sky, home, 7);
    sky.stroke();
  }

  function launch(home: Place) {
    const route = pick(scene.routes, Math.random());
    if (!route) return;
    const curve = curveBetween(project(route.from, size), project(home, size), route.kind);
    flights.push({ ...curve, colour: colours[route.kind], done: 0, duration: 1100 + curve.length * 1.6 });
  }

  function tick(now: number) {
    frame = requestAnimationFrame(tick);
    const passed = Math.min(now - last, 60);
    if (now - last < FRAME_MS) return;
    last = now;
    if (now > next && flights.length < MAX_FLIGHTS) {
      launch(scene.home!);
      next = now + 260 + Math.random() * 520;
    }
    for (const flight of flights) flight.done += passed / flight.duration;
    flights = flights.filter(({ done }) => done < 1 + 1 / FADE_SPEED);
    drawSky();
  }

  /** Starts or stops the pictures. */
  function run() {
    const wanted = seen && !document.hidden && !scene.paused && scene.home !== undefined && scene.routes.length > 0;
    if (wanted && !frame) {
      last = performance.now();
      frame = requestAnimationFrame(tick);
    } else if (!wanted && frame) {
      cancelAnimationFrame(frame);
      frame = 0;
    }
  }

  function repaint() {
    size = { width: host.clientWidth, height: host.clientHeight };
    if (!size.width) return;
    const style = getComputedStyle(document.documentElement);
    for (const [name, variable] of Object.entries(COLOURS)) colours[name as keyof typeof colours] = style.getPropertyValue(variable).trim();
    flights = [];
    fit(sky);
    drawGround();
    drawSky();
  }

  function show(wish: Scene) {
    const fresh = wish.routes !== scene.routes;
    scene = wish;
    flights = [];
    if (fresh) drawGround();
    drawSky();
    run();
  }

  const click = ({ clientX, clientY }: MouseEvent) => {
    const { left, top } = host.getBoundingClientRect();
    scene.onpick?.(placeAt([clientX - left, clientY - top], size));
  };
  const resized = new ResizeObserver(repaint);
  const scrolled = new IntersectionObserver((entries) => {
    seen = entries.at(-1)!.isIntersecting;
    run();
  });
  resized.observe(host);
  scrolled.observe(host);
  host.addEventListener('click', click);
  document.addEventListener('visibilitychange', run);
  repaint();

  return {
    show, repaint,
    destroy() {
      cancelAnimationFrame(frame);
      resized.disconnect();
      scrolled.disconnect();
      host.removeEventListener('click', click);
      document.removeEventListener('visibilitychange', run);
      ground.canvas.remove();
      sky.canvas.remove();
    },
  };
}
