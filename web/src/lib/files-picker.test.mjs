// The Files menu entry opens a person's only website instead of asking.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

test("with exactly one website the Files menu opens it, without a step back that jumps forward again", () => {
  const files = readFileSync(new URL("../SiteFiles.tsx", import.meta.url), "utf8");
  const picker = files.slice(files.indexOf("export function FilesSitePicker"));
  assert.match(picker, /const only = usable\.length === 1 \? usable\[0\]\.account_id : "";/);
  assert.match(picker, /if \(only\) void navigate\(\{ to: "\/websites\/sites\/\$accountId\/files", params: \{ accountId: only \}, search: \{ path: "public_html" \}, replace: true \}\)/);
});
