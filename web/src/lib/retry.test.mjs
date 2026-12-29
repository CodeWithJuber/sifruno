// "Try again" (hooks/use-retry.ts, components/retry-button.tsx): it shows
// that it is trying until there is an answer or an error, everywhere.
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const src = new URL("../", import.meta.url);
const read = (path) => readFileSync(new URL(path, src), "utf8");
const screens = readdirSync(src, { recursive: true }).map(String).filter((path) => /\.tsx?$/.test(path) && !path.startsWith("components/ui/"));

test("retry starts the read again and ends when that has an answer or an error", async () => {
  let attempts = 0;
  globalThis.retryHooks = { useCallback: (f) => f, useRef: (v) => ({ current: v }), useState: (v) => [v, (next) => { attempts = next(attempts); }] };
  const code = stripTypeScriptTypes(read("hooks/use-retry.ts")).replace(/import \{([^}]*)\} from "react";/, "const {$1} = globalThis.retryHooks;");
  const { useRetry } = await import(`data:text/javascript,${encodeURIComponent(code)}`);
  const { retry, settle } = useRetry();
  const ended = [];
  settle();
  const first = retry().then(() => ended.push("first"));
  const second = retry().then(() => ended.push("second"));
  await new Promise((done) => setTimeout(done, 5));
  assert.deepEqual([attempts, ended], [2, []], "nothing has answered yet");
  settle();
  await Promise.all([first, second]);
  assert.deepEqual(ended, ["first", "second"]);
});

test("a read that can be tried again says when it has ended, on an answer and on an error", () => {
  const users = screens.filter((path) => path !== "hooks/use-retry.ts" && /useRetry\(\)/.test(read(path)));
  assert.ok(users.length > 10, String(users.length));
  for (const path of users) {
    const text = read(path), hooks = text.match(/= useRetry\(\)/g).length;
    // The home page hands both on to its own reading.
    const ends = text.match(/\bsettle(\?\.)?\(\)/g)?.length ?? 0;
    assert.ok(ends >= hooks * 2, `${path}: ${hooks} reads, ${ends} ends`);
  }
});

test("no screen makes its own Try again button", () => {
  // Closing a customer goes on with another action, on another step.
  const own = screens.filter((path) => path !== "components/retry-button.tsx" && /<(Button|button)\b[^\n]*>Try again[^<]*<\/\1>/.test(read(path)));
  assert.deepEqual(own, ["customers/CloseCustomer.tsx"]);
});
