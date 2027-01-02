import test from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { extname, join, relative } from "node:path";

// The panel is also laid out from right to left (Arabic), so a class names
// the start and the end of a line, not the left and the right: ms-2, ps-9,
// start-3, text-end, border-s, rounded-e-lg (AGENTS.md, "UI").
const physical = /(?<![\w-])-?(?:(?:ml|mr|pl|pr|scroll-ml|scroll-mr|scroll-pl|scroll-pr|left|right|border-l|border-r|rounded-l|rounded-r|rounded-tl|rounded-tr|rounded-bl|rounded-br|inset-shadow-l|inset-shadow-r)-(?:\[|\(|\d|px\b|auto\b|full\b|none\b|sm\b|md\b|lg\b|xl\b|transparent\b|border\b)|(?:text|float|clear|origin)-(?:left|right)\b|(?:border|rounded)-(?:l|r|tl|tr|bl|br)\b(?!-))/g;

// Each of these places something by a side it is given, or pairs a physical
// class with its rtl: twin, because CSS has no logical word for it
// (transform-origin, translate).
const exceptions = {
  "components/ui/progress.tsx": ["origin-left", "origin-right"],
  "components/ui/sheet.tsx": undefined,
  "components/ui/sidebar.tsx": undefined,
  "components/ui/tooltip.tsx": undefined,
  // A name in a <bdi> is laid out from left to right and still starts at the
  // page's side.
  "SiteDomains.tsx": ["text-right"],
  "SiteProtection.tsx": ["text-right"],
  "websites/malware-scan.tsx": ["text-right"],
};

const root = new URL("..", import.meta.url).pathname;
const files = readdirSync(root, { recursive: true }).map(String).filter((name) => [".ts", ".tsx"].includes(extname(name)));
// Comments say "left" freely; only what is in quotes or a template is a class.
const classesIn = (source) => [...source.replace(/^\s*\/\/.*$/gm, "").matchAll(/"[^"\n]*"|`[^`]*`/g)].flatMap(([text]) => text.match(physical) ?? []);

test("finds a physical class, with its variants, and no logical one", () => {
  for (const bad of ["ml-2", "md:-mr-1", "pl-[3px]", "hover:left-0", "text-left", "rtl:text-right", "border-l", "border-r-2", "rounded-tl-lg", "rounded-l", "right-auto", "float-left", "-left-1/2"])
    assert.equal(classesIn(`<p className="${bad} flex">`).length, 1, bad);
  for (const good of ["ms-2 pe-1 start-0 end-auto text-start border-s rounded-e-lg", "side=left data-[side=right]:flex", "flex-col-reverse", "rounded-lg border-border", "html-5 xml-2", "the left side of it", "arrow-left"])
    assert.deepEqual(classesIn(`<p className="${good}">`), [], good);
});

test("no screen is laid out by left and right", () => {
  const found = [];
  for (const name of files) {
    const path = relative(root, join(root, name));
    const allowed = Object.hasOwn(exceptions, path) ? exceptions[path] ?? "all" : [];
    if (allowed === "all") continue;
    for (const match of classesIn(readFileSync(join(root, name), "utf8"))) if (!allowed.includes(match)) found.push(`web/src/${path}: ${match}`);
  }
  assert.deepEqual(found, [], "Use the logical class (ms-, pe-, start-, text-end), which follows the page's direction.");
});

test("every exception still has its reason", () => {
  for (const [path, allowed] of Object.entries(exceptions)) {
    const classes = classesIn(readFileSync(join(root, path), "utf8"));
    assert.ok(classes.length > 0, `${path} has no physical class left: take it off the list`);
    for (const one of allowed ?? []) assert.ok(classes.includes(one), `${path} no longer has ${one}`);
  }
});

// A figure written in the browser's own locale would have other digits and
// another order than the rest of an Arabic page.
test("figures are written in the locale of the panel's language", () => {
  const found = [];
  for (const name of files) readFileSync(join(root, name), "utf8").split("\n").forEach((line, index) => {
    if (/Intl\.(?:DateTime|Number|RelativeTime)Format\((?:\)|undefined|\[\])|\.toLocale(?:Date|Time)?String\((?:\)|undefined)/.test(line)) found.push(`web/src/${name}:${index + 1}`);
  });
  assert.deepEqual(found, [], "Pass globalThis.panelLocale (vite-env.d.ts), or use lib/format.ts.");
});
