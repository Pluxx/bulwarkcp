import { defaultKeymap, history, historyKeymap } from '@codemirror/commands';
import { bracketMatching, HighlightStyle, indentOnInput, StreamLanguage, syntaxHighlighting } from '@codemirror/language';
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search';
import { Compartment, EditorState, type Extension } from '@codemirror/state';
import { drawSelection, EditorView, highlightActiveLine, highlightActiveLineGutter, keymap, lineNumbers } from '@codemirror/view';
import { tags } from '@lezer/highlight';

export type Language = 'text' | 'yaml' | 'nginx' | 'shell' | 'json' | 'javascript' | 'typescript' | 'css' | 'html' | 'xml' | 'php' | 'python' | 'env' | 'toml' | 'dockerfile' | 'diff' | 'sql';

const loaders: Record<Exclude<Language, 'text'>, () => Promise<Extension>> = {
  yaml: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/yaml')).yaml),
  nginx: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/nginx')).nginx),
  shell: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/shell')).shell),
  json: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/javascript')).json),
  javascript: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/javascript')).javascript),
  typescript: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/javascript')).typescript),
  css: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/css')).css),
  html: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/xml')).html),
  xml: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/xml')).xml),
  php: async () => (await import('@codemirror/lang-php')).php(),
  python: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/python')).python),
  env: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/properties')).properties),
  toml: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/toml')).toml),
  dockerfile: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/dockerfile')).dockerFile),
  diff: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/diff')).diff),
  sql: async () => StreamLanguage.define((await import('@codemirror/legacy-modes/mode/sql')).standardSQL),
};

const theme = EditorView.theme({
  '&': { height: '100%', color: 'var(--o-fg)', backgroundColor: 'var(--o-surface)', fontSize: '13px' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'var(--o-font-mono)', lineHeight: '1.6' },
  '.cm-content': { caretColor: 'var(--o-fg)' },
  '.cm-cursor': { borderLeftColor: 'var(--o-fg)' },
  '.cm-gutters': { backgroundColor: 'var(--o-surface)', color: 'var(--o-subtle)', borderRight: '1px solid var(--o-border)' },
  '.cm-activeLine, .cm-activeLineGutter': { backgroundColor: 'var(--o-surface-2)' },
  '.cm-selectionBackground, &.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground': { backgroundColor: 'var(--o-selection)' },
  '.cm-searchMatch': { backgroundColor: 'var(--o-accent-soft)', outline: '1px solid var(--o-accent)' },
  '.cm-panels': { backgroundColor: 'var(--o-surface-2)', color: 'var(--o-fg)', borderTop: '1px solid var(--o-border-strong)' },
  '.cm-textfield, .cm-button': { borderRadius: '6px', border: '1px solid var(--o-border-strong)', background: 'var(--o-surface)', color: 'var(--o-fg)' },
});

const highlight = HighlightStyle.define([
  { tag: [tags.keyword, tags.tagName, tags.heading], color: 'var(--o-syn-kw)', fontWeight: '600' },
  { tag: [tags.function(tags.variableName), tags.typeName, tags.className, tags.definition(tags.propertyName), tags.link], color: 'var(--o-syn-fn)' },
  { tag: [tags.string, tags.inserted], color: 'var(--o-syn-str)' },
  { tag: [tags.number, tags.bool, tags.atom, tags.null], color: 'var(--o-syn-num)' },
  { tag: [tags.comment, tags.meta], color: 'var(--o-syn-cmt)', fontStyle: 'italic' },
  { tag: [tags.special(tags.variableName), tags.attributeName, tags.deleted], color: 'var(--o-syn-var)' },
  { tag: [tags.operator, tags.punctuation], color: 'var(--o-syn-op)' },
]);

type Options = { label: string; value: string; readonly: boolean; onchange: (text: string) => void; onsave: () => void };
export type EditorHandle = {
  setValue(text: string): void;
  setLanguage(language: Language): void;
  setReadonly(readonly: boolean): void;
  destroy(): void;
};

/**
 * CodeMirror writes its styles into a <style> element, which the CSP blocks. Inside a shadow root it uses
 * constructed style sheets instead, which are allowed. Design tokens reach into the shadow root.
 */
export function createEditor(host: HTMLElement, { label, value, readonly, onchange, onsave }: Options): EditorHandle {
  const root = host.shadowRoot ?? host.attachShadow({ mode: 'open' });
  const mode = new Compartment();
  const access = new Compartment();
  const accessOf = (locked: boolean) => [EditorState.readOnly.of(locked), EditorView.contentAttributes.of({ tabindex: '0', 'aria-label': label, 'aria-readonly': String(locked) })];
  const view = new EditorView({
    root,
    parent: root,
    state: EditorState.create({
      doc: value,
      extensions: [
        lineNumbers(), history(), drawSelection(), indentOnInput(), bracketMatching(), highlightActiveLine(), highlightActiveLineGutter(), highlightSelectionMatches(), search({ top: false }),
        // Tab moves the focus on (WCAG 2.1.2): indenting is Ctrl+] and Ctrl+[.
        keymap.of([{ key: 'Mod-s', run: () => (onsave(), true) }, ...defaultKeymap, ...historyKeymap, ...searchKeymap]),
        theme, syntaxHighlighting(highlight), mode.of([]), access.of(accessOf(readonly)),
        EditorView.updateListener.of((update) => {
          if (update.docChanged) onchange(update.state.doc.toString());
        }),
      ],
    }),
  });
  let wanted: Language = 'text';
  return {
    setValue(text) {
      if (text !== view.state.doc.toString()) view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } });
    },
    setLanguage(language) {
      if (language === wanted) return;
      wanted = language;
      if (language === 'text') return view.dispatch({ effects: mode.reconfigure([]) });
      void loaders[language]().then((extension) => {
        if (wanted === language) view.dispatch({ effects: mode.reconfigure(extension) });
      });
    },
    setReadonly(locked) {
      view.dispatch({ effects: access.reconfigure(accessOf(locked)) });
    },
    destroy: () => view.destroy(),
  };
}
