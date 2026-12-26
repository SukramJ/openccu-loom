// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
// @tailwindcss/node registers an ESM loader hook when this config is loaded.
// 4.3.5 uses `module.registerHooks()` where Node has it and falls back to
// `module.register()`, whose deprecation warning is DEP0205. The vite scripts
// in package.json suppress that warning with `--disable-warning=DEP0205`,
// which matters only for the fallback.
import tailwindcss from '@tailwindcss/vite';

// The SPA is mounted under /app/, and / redirects there. The daemon's
// router strips the /app/ prefix before the request reaches the embedded FS
// (internal/north/rest/router.go).
//
// Build (`vite build`) uses a RELATIVE base so emitted asset URLs resolve
// against the document location — which already carries any Home Assistant
// Ingress proxy prefix once the browser is at `<prefix>/app/`. The dev
// server keeps the absolute `/app/` base so `npm run dev` (opened at
// http://localhost:5173/app/) and its `/api` proxy keep working.
export default defineConfig(({ command }) => ({
  base: command === 'build' ? './' : '/app/',
  plugins: [svelte(), tailwindcss()],
  build: {
    // Ship the build output directly into the Go package so the
    // daemon's go:embed directive picks it up without an additional
    // copy step. The outDir is relative to the Vite project root.
    outDir: '../../internal/north/ui/spa_dist',
    emptyOutDir: true,
    sourcemap: true,
    // Vite warns about a chunk above 500 kB; it does not fail the build.
    // The daemon embeds the whole bundle, so growth should be seen here.
    chunkSizeWarningLimit: 500,
    rollupOptions: {
      output: {
        // Split third-party code into its own long-lived chunk so the
        // app chunk stays small and browser caches survive app-only
        // redeploys. bits-ui + lucide icons dominate vendor weight.
        // @thingfabric/fabric-ui is exempt: it carries the Matter pages, and in
        // the vendor chunk they would load on every view instead of with the
        // lazily imported Matter route.
        manualChunks(id) {
          if (id.includes('node_modules') && !id.includes('/@thingfabric/fabric-ui/')) {
            return 'vendor';
          }
          return undefined;
        },
      },
    },
  },
  server: {
    port: 5173,
    strictPort: true,
    // REST + WS proxied to the daemon so `npm run dev` works without
    // CORS gymnastics. Start the daemon on :8119 before dev:
    //   ./bin/openccu-loom run --config config.yaml
    proxy: {
      '/api': {
        target: 'http://localhost:8119',
        changeOrigin: true,
        ws: true,
      },
    },
  },
  // @thingfabric/fabric-ui ships Svelte/TypeScript sources, among them
  // `.svelte.ts` rune modules. The dev server's dependency optimizer hands
  // those to vite-plugin-svelte's optimize-module step, which compiles them
  // without stripping the type syntax first and fails on the first inline
  // `type` import — the dev server then dies at startup. Excluded, the
  // package is compiled on request by the regular plugin pipeline, as the
  // production build already does. Its one CommonJS dependency is
  // pre-bundled explicitly, because an excluded package's dependencies are
  // not discovered by the optimizer's scan.
  optimizeDeps: {
    exclude: ['@thingfabric/fabric-ui'],
    include: ['@thingfabric/fabric-ui > qrcode'],
  },
  resolve: {
    alias: {
      $lib: '/src/lib',
    },
  },
}));
