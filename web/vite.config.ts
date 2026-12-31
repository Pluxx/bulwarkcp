import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { existsSync, readFileSync } from 'node:fs';
import type { Plugin } from 'vite';
import { defineConfig } from 'vitest/config';
import { mockMiddleware } from './mock/server.ts';
import { flagFile, flagsPath } from './scripts/flags.mjs';

/** SvelteKit's route announcer carries a style attribute, which the CSP blocks. app.css hides it instead. */
function announcerWithoutInlineStyle(): Plugin {
  return {
    name: 'bcp:announcer',
    enforce: 'pre',
    transform(code, id) {
      if (!id.split('?')[0]!.endsWith('kit/src/runtime/components/root.svelte')) return;
      const changed = code.replace(/\s+style="position: absolute;[^"]*"/, '');
      if (changed === code) this.error('SvelteKit changed its announcer: check this plugin against the CSP');
      return { code: changed, map: null };
    },
  };
}

/** Fixture API for `vite dev`. Never part of a build. */
function mockApi(): Plugin {
  return {
    name: 'bcp:mock-api',
    apply: 'serve',
    configureServer(server) {
      if (!process.env.VITEST) server.middlewares.use(mockMiddleware());
    },
  };
}

/** For `vite dev`; scripts/postbuild.mjs copies them into a build. */
function flags(): Plugin {
  return {
    name: 'bcp:flags',
    apply: 'serve',
    configureServer(server) {
      server.middlewares.use(flagsPath, (request, response, next) => {
        const code = /^\/([A-Z]{2})\.svg$/.exec(request.url ?? '')?.[1];
        if (!code || !existsSync(flagFile(code))) return next();
        response.setHeader('Content-Type', 'image/svg+xml').end(readFileSync(flagFile(code)));
      });
    },
  };
}

export default defineConfig({
  define: { __FLAGS__: JSON.stringify(flagsPath) },
  plugins: [
    announcerWithoutInlineStyle(),
    tailwindcss(),
    mockApi(),
    flags(),
    sveltekit({
      compilerOptions: { runes: ({ filename }) => (filename.split(/[/\\]/).includes('node_modules') ? undefined : true) },
      adapter: adapter({ fallback: 'index.html' }),
      version: { pollInterval: 0 },
    }),
  ],
  // data: URLs would need an exception in the CSP
  build: { assetsInlineLimit: 0 },
  test: { include: ['tests/unit/**/*.test.ts'], environment: 'node' },
});
