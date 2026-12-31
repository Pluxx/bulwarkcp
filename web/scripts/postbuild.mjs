// Finishes web/build: moves SvelteKit's inline start script into a file (the CSP allows no inline code) and compresses everything.
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { brotliCompressSync, constants, gzipSync } from 'node:zlib';
import { copyFlags } from './flags.mjs';

const build = fileURLToPath(new URL('../build/', import.meta.url));
const indexFile = join(build, 'index.html');
let html = readFileSync(indexFile, 'utf8');

const inline = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)];
const [first] = inline;
if (!first || inline.length > 1) throw new Error(`Expected one inline script in index.html, found ${inline.length}`);
const [tag, code = ''] = first;
const hash = createHash('sha256').update(code).digest('base64url').slice(0, 8);
writeFileSync(join(build, `_app/immutable/start.${hash}.js`), code.trim().replace(/^\t+/gm, ''));
html = html.replace(tag, `<script src="/_app/immutable/start.${hash}.js"></script>`);
if (/\sstyle=|<style|\son\w+=|javascript:/i.test(html)) throw new Error('index.html contains inline code that the CSP blocks');
// The two fonts nearly every page needs load together with the styles, so that the text doesn't change its look.
const fonts = readdirSync(join(build, '_app/immutable/assets')).filter((name) => /^noto-(sans|mono)-latin\..*woff2$/.test(name));
if (fonts.length !== 2) throw new Error(`Expected two fonts to preload, found ${fonts.length}`);
html = html.replace('</title>', `</title>${fonts.map((name) => `<link rel="preload" href="/_app/immutable/assets/${name}" as="font" type="font/woff2" crossorigin />`).join('')}`);
writeFileSync(indexFile, html);

for (const name of readdirSync(build, { recursive: true, encoding: 'utf8' })) {
  const file = join(build, name);
  if (!/\.(js|css|html|svg|json|txt)$/.test(name) || !statSync(file).isFile()) continue;
  const content = readFileSync(file);
  if (content.length < 512) continue;
  writeFileSync(`${file}.br`, brotliCompressSync(content, { params: { [constants.BROTLI_PARAM_QUALITY]: 11, [constants.BROTLI_PARAM_SIZE_HINT]: content.length } }));
  writeFileSync(`${file}.gz`, gzipSync(content, { level: 9 }));
}
copyFlags(build); // after the compression, so that they stay single files
