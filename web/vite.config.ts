import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import type { Plugin } from 'vite';
import { defineConfig } from 'vitest/config';
import { mockMiddleware } from './mock/server.ts';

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

export default defineConfig({
  plugins: [
    announcerWithoutInlineStyle(),
    tailwindcss(),
    mockApi(),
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
