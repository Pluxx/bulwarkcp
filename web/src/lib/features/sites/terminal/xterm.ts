import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { copiedBy, harmless } from './clipboard.ts';
import { stepsTo } from './cursor.ts';
import './terminal.css';

/**
 * xterm.js writes <style> elements and style attributes, which the content security policy forbids. Until the returned function
 * is called, the page creates elements for it that do the same through the CSSOM, which is allowed. (Its option
 * documentOverride doesn't reach all places in version 6.)
 */
function allowStyles(): () => void {
  const element = (name: string, options?: ElementCreationOptions) => Document.prototype.createElement.call(document, name, options);
  const sheets = new Set<CSSStyleSheet>();
  const drop = (sheet: CSSStyleSheet) => {
    sheets.delete(sheet);
    document.adoptedStyleSheets = document.adoptedStyleSheets.filter((other) => other !== sheet);
  };
  const styleElement = () => {
    const sheet = new CSSStyleSheet();
    sheets.add(sheet);
    document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
    return Object.defineProperties(element('span'), {
      textContent: { set: (css: string) => sheet.replaceSync(css) },
      remove: {
        value(this: Element) {
          drop(sheet);
          Element.prototype.remove.call(this);
        },
      },
    });
  };
  const span = () =>
    Object.defineProperty(element('span'), 'setAttribute', {
      value(this: HTMLElement, name: string, value: string) {
        if (name === 'style') this.style.cssText = value;
        else Element.prototype.setAttribute.call(this, name, value);
      },
    });
  const value = (name: string, options?: ElementCreationOptions) => (name === 'style' ? styleElement() : name === 'span' ? span() : element(name, options));
  Object.defineProperty(document, 'createElement', { value, configurable: true });
  return () => {
    Reflect.deleteProperty(document, 'createElement');
    [...sheets].forEach(drop);
  };
}

export type Screen = {
  write: (data: Uint8Array) => Promise<void>;
  /** Asks first when the program would run the lines at once. */
  paste: (text: string) => Promise<void>;
  selection: () => string;
  /** As if typed: for keys that the keyboard of a phone doesn't have. */
  press: (data: string) => void;
  /** The program takes pasted text as one piece. */
  bracketed: () => boolean;
  arrow: (to: 'A' | 'B' | 'C' | 'D') => void;
  focus: () => void;
  colours: () => void;
  reader: (on: boolean) => void;
  size: () => { cols: number; rows: number };
  destroy: () => void;
};
type Options = {
  label: string;
  describedBy: string;
  reader: boolean;
  type: (data: string) => void;
  resize: () => void;
  selected: (any: boolean) => void;
  copy: () => void;
  leave: () => void;
  confirmLines: (lines: number) => Promise<boolean>;
  /** Asks first: the text of such a link may name another address. */
  confirmLink: (address: string) => Promise<boolean>;
  /** A program copies by itself. Without it, that is ignored. */
  programCopies: ((text: string) => void) | undefined;
};

const DOUBLE_CLICK_MS = 250;

function palette() {
  const style = getComputedStyle(document.documentElement);
  const of = (name: string) => style.getPropertyValue(`--o-${name}`).trim();
  return { background: of('surface'), foreground: of('fg'), cursor: of('fg'), cursorAccent: of('surface'), selectionBackground: of('selection'), selectionForeground: of('fg') };
}

export async function openScreen(host: HTMLElement, options: Options): Promise<Screen> {
  await loadFont();
  const stylesDone = allowStyles();
  try {
    return createScreen(host, options, stylesDone);
  } catch (error) {
    stylesDone();
    throw error;
  }
}

const fontFamily = () => `"JetBrains Mono", ${getComputedStyle(document.documentElement).getPropertyValue('--o-font-mono').trim()}`;
/** The cells are measured once, so it has to be there. */
const loadFont = () => Promise.all(['13px', 'bold 13px'].map((font) => document.fonts.load(`${font} ${fontFamily()}`))).catch(() => undefined);

function createScreen(host: HTMLElement, options: Options, stylesDone: () => void): Screen {
  const openLink = (address: string) => {
    if (/^https?:/i.test(address)) window.open(address, '_blank', 'noopener,noreferrer');
  };
  const term = new Terminal({
    fontFamily: fontFamily(), fontSize: 13, lineHeight: 1.25, scrollback: 5000, theme: palette(),
    minimumContrastRatio: 4.5, screenReaderMode: options.reader, macOptionClickForcesSelection: true,
    linkHandler: { activate: (_, address) => void options.confirmLink(address).then((yes) => yes && openLink(address)) },
  });
  const fit = new FitAddon();
  term.loadAddon(fit);
  term.loadAddon(new WebLinksAddon((_, address) => openLink(address)));
  term.parser.registerOscHandler(52, (sequence) => {
    const text = copiedBy(sequence);
    if (text) options.programCopies?.(text);
    return true;
  });
  term.open(host);
  term.textarea!.setAttribute('aria-label', options.label);
  term.textarea!.setAttribute('aria-describedby', options.describedBy);
  fit.fit();

  const paste = async (raw: string) => {
    const text = harmless(raw);
    const lines = text.replace(/[\r\n]+$/, '').split(/\r\n?|\n/).length;
    if (!text || (/[\r\n]/.test(text) && !term.modes.bracketedPasteMode && !(await options.confirmLines(lines)))) return;
    term.paste(text);
    term.focus();
  };
  const onPaste = (event: ClipboardEvent) => {
    event.preventDefault();
    event.stopPropagation();
    void paste(event.clipboardData?.getData('text/plain') ?? '');
  };
  host.addEventListener('paste', onPaste, true);

  // A click in the command line puts the cursor there. Line editors switch bracketed paste on while they wait for input, so
  // other programs never get arrow keys from it. Programs that know the mouse get the click itself.
  let clicked: ReturnType<typeof setTimeout> | undefined;
  let moves = '';
  const move = () => {
    clearTimeout(clicked);
    if (moves) options.type(moves);
    moves = '';
  };
  const onClick = (event: MouseEvent) => {
    clearTimeout(clicked);
    moves = '';
    const { bracketedPasteMode, mouseTrackingMode, applicationCursorKeysMode } = term.modes;
    const buffer = term.buffer.active;
    if (event.detail !== 1 || event.shiftKey || event.altKey || !bracketedPasteMode || mouseTrackingMode !== 'none' || buffer.type !== 'normal' || term.hasSelection()) return;
    const area = host.querySelector('.xterm-screen')!.getBoundingClientRect();
    const x = Math.floor(((event.clientX - area.left) / area.width) * term.cols);
    const y = Math.floor(((event.clientY - area.top) / area.height) * term.rows);
    if (x < 0 || y < 0 || x >= term.cols || y >= term.rows) return;
    const steps = stepsTo(buffer, term.cols, { x, y: buffer.viewportY + y });
    if (!steps) return;
    moves = `\u001b${applicationCursorKeysMode ? 'O' : '['}${steps < 0 ? 'D' : 'C'}`.repeat(Math.abs(steps));
    clicked = setTimeout(move, DOUBLE_CLICK_MS); // a double click selects a word instead
  };
  host.addEventListener('click', onClick);

  term.attachCustomKeyEventHandler((event) => {
    if (!event.ctrlKey || event.altKey || event.metaKey) return true;
    const key = event.key.toLowerCase();
    const act = (action: () => void) => {
      event.preventDefault();
      if (event.type === 'keydown') action();
      return false;
    };
    if (key === 'v') return false; // the browser pastes
    if (key === 'c' && (event.shiftKey || term.hasSelection())) return act(options.copy);
    if (key === 'x' && event.shiftKey) return act(options.leave);
    return true;
  });
  term.onData((data) => {
    move();
    options.type(data);
  });
  term.onResize(options.resize);
  term.onSelectionChange(() => options.selected(term.hasSelection()));
  const resizing = new ResizeObserver(() => fit.fit());
  resizing.observe(host);

  return {
    write: (data) => new Promise((resolve) => term.write(data, resolve)),
    paste,
    selection: () => term.getSelection(),
    press: (data) => term.input(data),
    bracketed: () => term.modes.bracketedPasteMode,
    arrow: (to) => term.input(`\u001b${term.modes.applicationCursorKeysMode ? 'O' : '['}${to}`),
    focus: () => term.focus(),
    colours: () => (term.options.theme = palette()),
    reader: (on) => (term.options.screenReaderMode = on),
    size: () => ({ cols: Math.min(Math.max(term.cols, 2), 500), rows: Math.min(Math.max(term.rows, 2), 300) }),
    destroy() {
      clearTimeout(clicked);
      resizing.disconnect();
      host.removeEventListener('paste', onPaste, true);
      host.removeEventListener('click', onClick);
      term.dispose();
      stylesDone();
    },
  };
}
