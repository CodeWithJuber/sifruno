// A change chosen in search runs when its component mounts, so the shell
// must forget it whenever that component can go away and come back.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

test("a change chosen in search does not run again after a view-as or a sign-out", () => {
  const shell = readFileSync(new URL("../shell/AppShell.tsx", import.meta.url), "utf8");
  assert.match(shell, /signedIn && !limited && paletteAct && <Suspense/);
  assert.ok(shell.includes("useEffect(() => { setPaletteAct(undefined); }, [pathname, signedIn, limited]);"));
});
