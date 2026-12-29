// Serves web/build with the mock API and the same security headers as internal/webui: `pnpm serve [port]`
import { existsSync, readFileSync, statSync } from 'node:fs';
import { createServer } from 'node:http';
import { extname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { mockMiddleware } from '../mock/server.ts';

const build = fileURLToPath(new URL('../build/', import.meta.url));
const TYPES: Record<string, string> = { '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.html': 'text/html; charset=utf-8', '.json': 'application/json', '.png': 'image/png', '.webmanifest': 'application/manifest+json' };
// Keep in step with internal/webui/webui.go.
const HEADERS = {
  'Content-Security-Policy': "default-src 'self'; script-src 'self'; style-src 'self'; manifest-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; require-trusted-types-for 'script'; trusted-types svelte-trusted-html bcp-worker bcp-push; form-action 'self' http://127.0.0.1:8444",
  'X-Content-Type-Options': 'nosniff',
  'Referrer-Policy': 'strict-origin',
};
const mock = mockMiddleware();

const server = createServer((request, response) => {
  void mock(request, response, () => {
    const path = decodeURIComponent(new URL(request.url ?? '/', 'http://x').pathname);
    const wanted = join(build, path);
    const found = wanted.startsWith(build) && existsSync(wanted) && statSync(wanted).isFile();
    if (!found && path.startsWith('/_app/')) return void response.writeHead(404).end();
    const file = found ? wanted : join(build, 'index.html');
    response.writeHead(200, { ...HEADERS, 'Content-Type': TYPES[extname(file)] ?? 'application/octet-stream', 'Cache-Control': 'no-cache' }).end(readFileSync(file));
  });
});
const port = Number(process.argv[2] ?? 4173);
server.listen(port, () => console.log(`http://localhost:${port}`));
