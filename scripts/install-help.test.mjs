// get.sh hands every option it does not know to install.sh, and its --help
// lists them: an option of install.sh that get.sh leaves out is never found
// by somebody who installs with the one line.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const help = (file) => readFileSync(new URL(file, import.meta.url), "utf8").match(/^usage\(\) \{\n  cat <<'USAGE'\n([\s\S]*?)^USAGE$/m)[1];
const options = (text) => [...text.matchAll(/^  (?:-\w, )?(--[a-z0-9-]+)/gm)].map((m) => m[1]);

test("get.sh --help lists every option of install.sh --help", () => {
  const all = options(help("./install/install.sh")), own = options(help("./install/get.sh"));
  assert.ok(all.includes("--dry-run") && all.length > 10, all.join(" "));
  assert.deepEqual(all.filter((option) => !own.includes(option)), []);
  for (const option of ["--version", "--release-url", "--sha256", "--help"]) assert.ok(own.includes(option), option);
});
