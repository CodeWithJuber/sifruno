import assert from "node:assert/strict";
import test from "node:test";
import { transform } from "lightningcss";
import config from "../../vite.config.ts";

// The build's own CSS step, for the oldest browsers Vite builds for.
const built = (css) => transform({ filename: "a.css", code: Buffer.from(css), minify: true, ...config.css.lightningcss, targets: { chrome: 111 << 16, safari: (16 << 16) | (4 << 8) } }).code.toString();

test("the build asks for the direction of the page, never for its language", () => {
  const css = built('.a:where(:dir(rtl), [dir="rtl"], [dir="rtl"] *) { rotate: 180deg } .b:where(:dir(ltr)) { color: red }');
  assert.match(css, /:dir\(rtl\)/);
  assert.match(css, /:dir\(ltr\)/);
  // ur-Latn, Roman Urdu, is left to right, and :lang(ur) matches it.
  assert.doesNotMatch(css, /:lang\(/);
});
