// The installer's words read as rows wherever they show, the
// certificate-not-renewed notice included.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

test("the certificate-not-renewed notice shows the installer's words in InstallerSteps' rows, not one paragraph", () => {
  const domains = readFileSync(new URL("../SiteDomains.tsx", import.meta.url), "utf8");
  assert.match(domains, /<InstallerFill fill=\{words\.fill\} testId="certificate-not-renewed-fill" \/>/);
  const commands = readFileSync(new URL("../components/command-line.tsx", import.meta.url), "utf8");
  assert.match(commands, /<InstallerFill fill=\{step\.fill\} testId=\{`\$\{testId\}-fill`\} \/>/);
});
