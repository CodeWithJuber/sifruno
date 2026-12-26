// Puts the licence texts into a release (build-release.sh):
//
//   node release-licenses.mjs RELEASE_DIR PROGRAM...
//
// LICENSE, NOTICE, LICENSING.md and LICENSES/ are Sifruno's own, as in the
// repository; third-party/ holds the licences of what the programs and the
// panel were built from. The licences ask for both to go with a copy.
import { execFileSync } from 'node:child_process';
import { cp } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { copyLicenses, moduleFormat } from '../third-party-licenses.mjs';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..');
const [release, ...programs] = process.argv.slice(2);
if (!release || !programs.length) {
  console.error('usage: node release-licenses.mjs RELEASE_DIR PROGRAM...');
  process.exit(2);
}
const go = (...args) => execFileSync('go', args, { cwd: root, encoding: 'utf8', maxBuffer: 8 << 20,
  env: { ...process.env, GOOS: 'linux', GOARCH: 'amd64', CGO_ENABLED: '0' } });

for (const name of ['LICENSE', 'NOTICE', 'LICENSING.md', 'LICENSES']) await cp(join(root, name), join(release, name), { recursive: true });
const index = await copyLicenses({ root, destination: join(release, 'third-party'), goRoot: go('env', 'GOROOT').trim(),
  modules: go('list', '-mod=readonly', '-buildvcs=false', '-deps', '-f', moduleFormat, ...programs.map((name) => `./cmd/${name}`)) });
console.log(`Licences of ${index.length} third-party parts`);
