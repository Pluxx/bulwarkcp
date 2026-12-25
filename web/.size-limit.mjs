import { readdirSync, readFileSync } from 'node:fs';

// Every script index.html loads counts as "initial"; all other chunks load with a route, a chart or the editor.
const html = readFileSync(new URL('./build/index.html', import.meta.url), 'utf8');
const initial = [...html.matchAll(/(?:src|href)="\/([^"]+\.js)"/g)].map(([, file]) => `build/${file}`);
const later = ['chunks', 'nodes', 'entry', 'workers', 'assets']
  .flatMap((folder) => {
    try {
      return readdirSync(new URL(`./build/_app/immutable/${folder}`, import.meta.url)).map((name) => `build/_app/immutable/${folder}/${name}`);
    } catch {
      return [];
    }
  })
  .filter((file) => file.endsWith('.js') && !initial.includes(file));

// The code editor and its languages and the terminal load on first use and are large by nature.
const isEditor = (file) => /cm-editor|xterm-helper-textarea|\.deserialize\(\{version/.test(readFileSync(new URL(file, import.meta.url), 'utf8'));

export default [
  { name: 'initial JS', path: initial, limit: '150 kB', brotli: true },
  { name: 'CSS', path: 'build/_app/immutable/assets/*.css', limit: '25 kB', brotli: true },
  ...later.map((path) => ({ name: path.split('/').slice(-2).join('/'), path, limit: isEditor(path) ? '100 kB' : '30 kB', brotli: true })),
];
