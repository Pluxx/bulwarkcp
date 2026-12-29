/** Pieces of the text of a screen that look the same. */
export type Piece = { text: string; colour?: string; back?: string; bold?: boolean };

/** The first 16 colours. The picture is always dark: that is what most programs choose their colours for. */
const COLOURS = ['#5c6370', '#e06c75', '#98c379', '#e5c07b', '#61afef', '#c678dd', '#56b6c2', '#dcdfe4', '#7f848e', '#ff7b86', '#b5e890', '#ffd787', '#82c4ff', '#e29df5', '#7fdbe6', '#ffffff'];

const two = (value: number) => Math.min(255, Math.max(0, value | 0)).toString(16).padStart(2, '0');
const mix = (red: number, green: number, blue: number) => `#${two(red)}${two(green)}${two(blue)}`;

function indexed(at: number): string | undefined {
  if (at < 16) return COLOURS[at];
  if (at > 255) return undefined;
  if (at >= 232) return mix(8 + (at - 232) * 10, 8 + (at - 232) * 10, 8 + (at - 232) * 10);
  const level = (step: number) => (step ? 55 + step * 40 : 0);
  const cube = at - 16;
  return mix(level(Math.floor(cube / 36)), level(Math.floor(cube / 6) % 6), level(cube % 6));
}

const BACK = '#16181d';
const FRONT = '#dcdfe4';

const channels = (colour: string) => [1, 3, 5].map((at) => parseInt(colour.slice(at, at + 2), 16));
function luminance(colour: string): number {
  const [red, green, blue] = channels(colour).map((value) => (value <= 10 ? value / 3294.6 : ((value / 255 + 0.055) / 1.055) ** 2.4)) as [number, number, number];
  return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
}
function contrast(one: string, other: string): number {
  const [light, dark] = [luminance(one), luminance(other)].sort((a, b) => b - a) as [number, number];
  return (light + 0.05) / (dark + 0.05);
}
/** Moves a colour towards white or black until it can be read, as the console does. */
function readable(colour: string, back: string): string {
  const goal = contrast('#ffffff', back) >= contrast('#000000', back) ? 255 : 0;
  let best = colour;
  for (let share = 0.1; contrast(best, back) < 4.5 && share <= 1.01; share += 0.1) {
    const [red, green, blue] = channels(colour).map((value) => value + (goal - value) * share) as [number, number, number];
    best = mix(red, green, blue);
  }
  return best;
}

/** Far more than a screen has. The workspace writes the text, and may write anything. */
const MOST = 5000;

type Look = { colour?: string; back?: string; bold?: boolean; swapped?: boolean };

/** Applies one sequence such as "1;38;5;12". */
function restyle(look: Look, codes: string): Look {
  const list = codes.split(/[;:]/).map(Number);
  const next = { ...look };
  for (let i = 0; i < list.length; i++) {
    const code = list[i]!;
    if (code === 0) for (const key of Object.keys(next) as (keyof Look)[]) delete next[key];
    else if (code === 1) next.bold = true;
    else if (code === 22) next.bold = false;
    else if (code === 7) next.swapped = true;
    else if (code === 27) next.swapped = false;
    else if (code === 39) next.colour = undefined;
    else if (code === 49) next.back = undefined;
    else if (code >= 30 && code <= 37) next.colour = COLOURS[code - 30];
    else if (code >= 90 && code <= 97) next.colour = COLOURS[code - 82];
    else if (code >= 40 && code <= 47) next.back = COLOURS[code - 40];
    else if (code >= 100 && code <= 107) next.back = COLOURS[code - 92];
    else if (code === 38 || code === 48) {
      const direct = list[i + 1] === 2;
      const colour = direct ? mix(list[i + 2] ?? 0, list[i + 3] ?? 0, list[i + 4] ?? 0) : indexed(list[i + 2] ?? 0);
      next[code === 38 ? 'colour' : 'back'] = colour;
      i += direct ? 4 : 2;
    }
  }
  return next;
}

// Colours, other sequences, and those that set titles or links up to their end.
const SEQUENCE = /\u001b(?:\[([0-9;:]*)m|\[[0-9;:?<=>]*[ -/]*[@-~]|[\]P^_][^\u001b]*(?:\u001b\\)?|[ -/]*[0-~])/g;

/** What tmux wrote down of a screen, without the empty lines below. Unknown sequences are left out. */
export function readScreen(text: string): { pieces: Piece[]; columns: number } {
  const pieces: Piece[] = [];
  let look: Look = {};
  const add = (part: string) => {
    if (!part || pieces.length === MOST) return;
    const { colour, back, bold, swapped } = look;
    const behind = swapped ? (colour ?? FRONT) : back;
    const front = swapped ? (back ?? BACK) : colour;
    pieces.push({ text: part, colour: front || behind ? readable(front ?? FRONT, behind ?? BACK) : undefined, back: behind, bold });
  };
  const shown = text.trimEnd();
  let from = 0;
  for (const found of shown.matchAll(SEQUENCE)) {
    add(shown.slice(from, found.index).replaceAll('\u001b', ''));
    if (found[1] !== undefined) look = restyle(look, found[1]);
    from = found.index + found[0].length;
  }
  add(shown.slice(from).replaceAll('\u001b', ''));
  const columns = pieces.map((piece) => piece.text).join('').split('\n').reduce((most, line) => Math.max(most, Math.min(line.length, 400)), 60);
  return { pieces, columns };
}
