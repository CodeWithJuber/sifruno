// Copies the licence of everything a built Sifruno carries: the Go standard
// library and the Go modules in its programs, and the npm packages in its
// panel. A package without a licence file stops the build.
import { copyFile, lstat, mkdir, readFile, readdir, writeFile } from 'node:fs/promises';
import { dirname, join, relative, sep } from 'node:path';

// For go list -deps -f: one line for each module a program is made of.
export const moduleFormat = '{{if .Module}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}';

const licenceFile = /^(license|licence|copying|notice|patents)(\.|$|-)/i;

// copyLicenses writes the licence files below destination, and index.json
// with each part's name, version and files. modules is what go list answers
// for moduleFormat; tools are more npm packages by their label.
export async function copyLicenses({ root, destination, goRoot, modules, tools = {} }) {
  const index = [];
  async function licenses(directory, label, metadata) {
    const copied = [];
    for (const name of (await readdir(directory)).filter((n) => licenceFile.test(n)).sort()) {
      const source = join(directory, name);
      if (!(await lstat(source)).isFile()) continue;
      const output = join(destination, label, name);
      await mkdir(dirname(output), { recursive: true });
      await copyFile(source, output);
      copied.push(relative(destination, output).split(sep).join('/'));
    }
    if (!copied.length) throw new Error(`License notice is missing for ${label}`);
    index.push({ ...metadata, files: copied });
  }
  const npm = async (directory) => {
    const pkg = JSON.parse(await readFile(join(directory, 'package.json'), 'utf8'));
    return { pkg, metadata: { name: pkg.name, version: pkg.version, declared_license: pkg.license } };
  };

  await licenses(goRoot, 'go', { name: 'Go', source: 'https://go.dev' });
  for (const line of [...new Set(modules.split(/\r?\n/).filter(Boolean))].sort()) {
    const [name, version, directory] = line.split('|');
    if (!version) continue; // Sifruno itself
    await licenses(directory, `go-modules/${name.replaceAll('/', '__')}@${version}`, { name, version, source: 'Go module build dependency' });
  }

  // The panel's packages and what they need at run time. The shadcn CLI is a
  // build tool: its licence covers the component source it generated, and
  // what the CLI itself needs is not in the panel.
  const web = JSON.parse(await readFile(join(root, 'web/package.json'), 'utf8'));
  const queue = [...Object.keys(web.dependencies).filter((name) => name !== 'shadcn'), 'tailwindcss'];
  const seen = new Set();
  while (queue.length) {
    const name = queue.shift();
    if (seen.has(name)) continue;
    seen.add(name);
    const directory = join(root, 'web/node_modules', name);
    const { pkg, metadata } = await npm(directory);
    await licenses(directory, `ui/${name.replaceAll('/', '__')}`, metadata);
    queue.push(...Object.keys(pkg.dependencies ?? {}).filter((dep) => !dep.startsWith('@types/')));
  }
  for (const [label, directory] of Object.entries({ shadcn: join(root, 'web/node_modules/shadcn'), ...tools })) {
    await licenses(directory, `build-tools/${label}`, (await npm(directory)).metadata);
  }
  await writeFile(join(destination, 'index.json'), JSON.stringify(index, null, 2) + '\n');
  return index;
}
