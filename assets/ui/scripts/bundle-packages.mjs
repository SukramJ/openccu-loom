// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Prints the npm packages whose code is in the built web interface, as JSON.
// The bundler answers, not package.json: both builds of `npm run build` run
// without writing, and a package counts when a module of it has bytes in a
// chunk, brings a style, or gives an asset. Run by `make third-party-licenses`.
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join, relative, sep } from 'node:path';
import { build } from 'vite';

const root = process.cwd();
const require = createRequire(join(root, 'package.json'));
const packages = new Map();

function add(path) {
  if (packages.has(path)) return;
  const { name, version } = JSON.parse(readFileSync(join(root, path, 'package.json'), 'utf8'));
  packages.set(path, { path, name, version });
}

// The runtime helpers of the two tools have no file.
function addVirtual(id) {
  const tool = /^\0(vite|rolldown)\//.exec(id);
  if (!tool) throw new Error(`module ${JSON.stringify(id)} belongs to no package`);
  add(`node_modules/${tool[1]}`);
}

function addFile(file) {
  const parts = relative(root, file).split(sep);
  const at = parts.lastIndexOf('node_modules');
  if (at < 0) {
    if (!['src', 'public', 'index.html'].includes(parts[0])) throw new Error(`${file} belongs to no package`);
    return;
  }
  add(parts.slice(0, at + (parts[at + 1].startsWith('@') ? 3 : 2)).join('/'));
}

// Tailwind inlines what a stylesheet imports before the bundler sees it.
function addStyleImports(file) {
  const css = readFileSync(file, 'utf8').replace(/\/\*[^]*?\*\//g, '');
  for (const [, , spec] of css.matchAll(/@(import|plugin|config)\s+["']([^"']+)["']/g)) {
    let target;
    if (spec.startsWith('.')) target = join(dirname(file), spec);
    else if (/^(@[^/]+\/)?[^/]+$/.test(spec)) target = join(root, 'node_modules', spec, 'index.css');
    else target = require.resolve(spec);
    addFile(target);
    addStyleImports(target);
  }
}

function collect() {
  return {
    name: 'bundle-packages',
    generateBundle(_options, bundle) {
      for (const output of Object.values(bundle)) {
        if (output.type === 'chunk') {
          for (const [id, module] of Object.entries(output.modules)) {
            if (module.renderedLength === 0) continue;
            if (id.startsWith('\0')) addVirtual(id);
            else addFile(id.split('?')[0]);
          }
        } else {
          for (const name of output.originalFileNames ?? []) addFile(join(root, name));
        }
      }
      for (const id of this.getModuleIds()) {
        const [file, query = ''] = id.split('?');
        if (file.endsWith('.css')) {
          addFile(file);
          addStyleImports(file);
        } else if (query.includes('type=style')) {
          addFile(file);
        }
      }
    },
  };
}

for (const configFile of ['vite.config.ts', 'vite.component.config.ts']) {
  await build({ configFile, logLevel: 'silent', build: { write: false }, plugins: [collect()] });
}
const sorted = [...packages.values()].sort((a, b) => (a.path < b.path ? -1 : 1));
process.stdout.write(`${JSON.stringify(sorted, null, 2)}\n`);
