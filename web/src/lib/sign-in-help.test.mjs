// The sign-in form says what to do after losing a password or a phone, in
// words that are the same for every username.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

test("the sign-in form says how to get back in, without saying whether a username exists", () => {
  const gate = readFileSync(new URL("../shell/AuthGate.tsx", import.meta.url), "utf8");
  const line = /<p [^>]*data-testid="sign-in-lost">(.*)<\/p>/.exec(gate)?.[1] ?? "";
  assert.ok(line.startsWith("Lost your password or phone? Ask your host for a new setup link."));
  assert.match(line, /an admin login cannot be reset yet/);
  // The only thing that changes the words is where the browser is.
  assert.deepEqual(line.match(/\{[^}]*\}/g), ['{onThisServer() ? ", but the server\'s access key still signs you in" : ""}']);
});
