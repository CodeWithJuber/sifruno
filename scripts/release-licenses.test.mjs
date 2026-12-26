import test from 'node:test';
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { copyLicenses } from './third-party-licenses.mjs';

function tree(t, files) {
  const root = mkdtempSync(join(tmpdir(), 'sifruno-licences-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  for (const [name, content] of Object.entries(files)) {
    mkdirSync(dirname(join(root, name)), { recursive: true });
    writeFileSync(join(root, name), typeof content === 'string' ? content : JSON.stringify(content));
  }
  return root;
}
const files = {
  'go/LICENSE': 'go', 'go/PATENTS': 'patents', 'go/README.md': 'x',
  'mod/dns/LICENSE': 'dns', 'mod/dns/COPYRIGHT.txt': 'x',
  'web/package.json': { dependencies: { panel: '1.0.0', shadcn: '4.0.0' } },
  'web/node_modules/panel/package.json': { name: 'panel', version: '1.0.0', license: 'MIT', dependencies: { deep: '1', '@types/deep': '1' } },
  'web/node_modules/panel/LICENSE.md': 'panel',
  'web/node_modules/deep/package.json': { name: 'deep', version: '2.0.0', license: 'ISC' }, 'web/node_modules/deep/licence': 'deep',
  'web/node_modules/tailwindcss/package.json': { name: 'tailwindcss', version: '4.0.0', license: 'MIT' }, 'web/node_modules/tailwindcss/LICENSE': 'tw',
  'web/node_modules/shadcn/package.json': { name: 'shadcn', version: '4.0.0', license: 'MIT', dependencies: { cli: '1' } }, 'web/node_modules/shadcn/LICENSE.md': 'sh',
};
const modules = (root) => `sifruno||${root}\nexample.org/dns|v1.2.3|${join(root, 'mod/dns')}\nexample.org/dns|v1.2.3|${join(root, 'mod/dns')}\n`;

test('a release carries the licence of every module and package it was built from', async (t) => {
  const root = tree(t, files), destination = join(root, 'out');
  const index = await copyLicenses({ root, destination, goRoot: join(root, 'go'), modules: modules(root) });
  // Sifruno's own module is not a third party's, and what only the shadcn
  // CLI needs is not in the panel.
  assert.deepEqual(index.map((part) => [part.name, part.files]), [
    ['Go', ['go/LICENSE', 'go/PATENTS']],
    ['example.org/dns', ['go-modules/example.org__dns@v1.2.3/LICENSE']],
    ['panel', ['ui/panel/LICENSE.md']],
    ['tailwindcss', ['ui/tailwindcss/LICENSE']],
    ['deep', ['ui/deep/licence']],
    ['shadcn', ['build-tools/shadcn/LICENSE.md']],
  ]);
  assert.equal(readFileSync(join(destination, 'ui/deep/licence'), 'utf8'), 'deep');
  assert.deepEqual(JSON.parse(readFileSync(join(destination, 'index.json'), 'utf8')), index);
});

test('a package without a licence file stops the build', async (t) => {
  const { 'web/node_modules/deep/licence': _, ...without } = files;
  const root = tree(t, without);
  await assert.rejects(copyLicenses({ root, destination: join(root, 'out'), goRoot: join(root, 'go'), modules: modules(root) }), /missing for ui\/deep/);
});

test('build-release.sh packs the licences and lists them in SHA256SUMS', () => {
  const build = readFileSync(new URL('./install/build-release.sh', import.meta.url), 'utf8');
  assert.match(build, /node "\$HERE\/release-licenses\.mjs" "\$root" "\$\{programs\[@\]\}"/);
  assert.match(build, /find bin .* LICENSE NOTICE LICENSING\.md LICENSES third-party -type f -print0/);
});
