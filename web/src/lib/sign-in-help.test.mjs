// The sign-in form says what to do after losing a password or a phone, in
// words that are the same for every username.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

test("the sign-in form says how to get back in, without saying whether a username exists", () => {
  const gate = readFileSync(new URL("../shell/AuthGate.tsx", import.meta.url), "utf8");
  const line = /<p [^>]*data-testid="sign-in-lost">\{t\("(.*)"\)\}<\/p>/.exec(gate)?.[1] ?? "";
  assert.match(gate, /<Disclosure label=\{t\("Lost your password or phone\?"\)\}[^>]*>\s*<p [^>]*data-testid="sign-in-lost">/);
  assert.ok(line.startsWith("Ask your host for a new setup link."));
  // An admin reads both ways back, wherever the browser is.
  assert.match(line, /its access key signs you in on the server itself/);
  assert.match(line, /the installation guide says how to set up the admin again with panelctl admin reset/);
  assert.doesNotMatch(line, /\{/);
  const guide = readFileSync(new URL("../../../docs/installation.md", import.meta.url), "utf8");
  assert.match(guide, /To set up the admin again/);
});
