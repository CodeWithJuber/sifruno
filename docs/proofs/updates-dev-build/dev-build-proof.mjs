// Browser proof for the Updates page on a development build: it is never
// told a release is an update, says so in plain words, and offers the
// release as its own "Install vX instead" action with a confirm dialog;
// a release install with a newer release is unchanged. 1440 and 390 px,
// deviceScaleFactor 2.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes web/src/lib/updates-api.ts
// accepts. No panel server, no broker, no dev VM. Nothing here is a secret
// (the CSRF value is 43 letters "c"; the commit is made up).
//   node dev-build-proof.mjs <origin> <out-dir>
import { createRequire } from "node:module";
import { mkdirSync } from "node:fs";
import { join } from "node:path";
const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, out] = process.argv.slice(2);
if (!origin || !out) { console.error("usage: node dev-build-proof.mjs <origin> <out-dir>"); process.exit(2); }
mkdirSync(out, { recursive: true });

const csrf = "c".repeat(43);
const session = { authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", username: "admin", role: "admin" };
const found = (tag) => ({ state: "found", tag, published_at: "2026-12-01T09:30:00Z", notes_url: `https://github.com/CodeWithJuber/sifruno/releases/tag/${tag}`, installable: true, checked_at: "2026-12-11T09:59:00Z" });
const devBuild = { version: "dev (3f9c2ab)", release: false, commit: "3f9c2ab" };
const reports = {
  dev: { installed: devBuild, latest: found("v0.1.0"), update_available: false, release_installable: true, can_update: true, run: null },
  release: { installed: { version: "v0.1.0", release: true }, latest: found("v0.2.0"), update_available: true, release_installable: false, can_update: true, run: null },
};
const running = (r, tag) => ({ ...r, run: { state: "running", tag, started_at: "2026-12-11T10:00:00Z" } });
const refused409 = { type: "about:blank", title: "Conflict", status: 409, detail: "This server runs a development build of Sifruno (dev (3f9c2ab)), so Sifruno cannot tell whether v0.1.0 is newer or older than it, and nothing was started. If you want v0.1.0 to replace this build, choose Install v0.1.0 instead on the Updates page.", errors: [{ message: "POST /api/v1/updates: replace_development_build is not true; installed dev (3f9c2ab), not a release" }] };

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { ok ? pass++ : fail++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? `  [${detail}]` : ""}`); };

const browser = await chromium.launch();
for (const width of [1440, 390]) {
  const phone = width < 768;
  const at = `${width} px`;
  // One scenario per fresh page: which report, and what a POST answers.
  async function open(kind, { post = "ok" } = {}) {
    const ctx = await browser.newContext({ viewport: { width, height: phone ? 844 : 1000 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone, reducedMotion: "reduce" });
    const page = await ctx.newPage();
    await page.clock.setFixedTime(new Date("2026-12-11T10:00:00Z"));
    // The browser logs "Failed to load resource" for each answer the stand-in
    // gives with an error status on purpose; those are taken off the list
    // below, one for each such answer, and the paths are printed.
    const errors = [], posts = [], refused = [];
    page.on("pageerror", (e) => errors.push(e.message));
    page.on("console", (m) => { if (m.type() === "error") errors.push(m.text()); });
    let report = reports[kind];
    await ctx.route("**/api/**", async (route) => {
      const request = route.request();
      const p = new URL(request.url()).pathname;
      const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
      if (p === "/api/v1/session/setup") return json(200, { admin_required: false });
      if (p === "/api/v1/session") return json(200, session);
      if (p === "/api/v1/updates" && request.method() === "POST") {
        posts.push({ body: JSON.parse(request.postData() ?? "{}"), csrf: request.headers()["x-csrf-token"] === csrf ? "[redacted]" : "wrong" });
        if (post === "refuse") { refused.push("409 POST /api/v1/updates"); return json(409, refused409, "application/problem+json"); }
        report = running(report, posts.at(-1).body.tag);
        return json(200, report);
      }
      if (p === "/api/v1/updates") return json(200, report);
      refused.push(`404 ${p}`);
      return json(404, { status: 404, title: "Not Found", detail: `stand-in has no ${p}` }, "application/problem+json");
    });
    await page.goto(`${origin}/updates`);
    await page.getByTestId("updates-installed").waitFor();
    // What is left once the stand-in's own error answers are taken off.
    const pageErrors = () => {
      const left = [...errors];
      for (const r of refused) { const i = left.findIndex((e) => e.includes(`status of ${r.slice(0, 3)}`)); if (i >= 0) left.splice(i, 1); }
      return left;
    };
    return { ctx, page, errors: { get length() { return pageErrors().length; }, join: (sep) => pageErrors().join(sep), filter: (f) => pageErrors().filter(f) }, posts, refused };
  }
  const overflow = (page) => page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1);
  // A dialog fades in: wait for every running animation to end before the picture.
  const shot = async (page, name) => {
    await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished.catch(() => undefined))));
    await page.screenshot({ path: join(out, `${name}-${width}.png`), fullPage: true });
  };
  const body = (page) => page.locator("main").innerText();

  // (a) A development build with a release found.
  {
    const { ctx, page, errors, posts, refused } = await open("dev");
    await page.getByTestId("updates-replaceable").waitFor();
    const text = await body(page);
    check(`dev build, ${at}: says a development build of Sifruno is installed`, (await page.getByTestId("updates-installed").innerText()) === "A development build of Sifruno is installed");
    check(`dev build, ${at}: no "Update available", no Update now`, !/update available|is available/i.test(text) && await page.getByTestId("update-now").count() === 0 && await page.getByTestId("updates-available").count() === 0, text.replace(/\s+/g, " ").slice(0, 160));
    check(`dev build, ${at}: plain explanation that Sifruno cannot tell newer from older`, /development build, one made from source rather than a published release, so Sifruno cannot tell whether a release is newer or older than it/.test(await page.getByTestId("updates-development").innerText()) && /cannot tell whether it is newer or older than this build/.test(await page.getByTestId("updates-replaceable").innerText()));
    check(`dev build, ${at}: the latest release v0.1.0 is still shown`, /^v0\.1\.0 \(.*2026.*\)/.test(await page.getByTestId("updates-latest").innerText()));
    check(`dev build, ${at}: the commit is under Technical details, closed`, !(await page.getByTestId("updates-development-details").evaluate((d) => d.open)) && !(await page.getByTestId("updates-development").innerText()).includes("3f9c2ab"));
    const replaceText = (await page.getByTestId("update-replace").innerText()).trim(); // exact: a gap around the tag shows as a line break here
    // The outline variant's classes (web/src/components/ui/button.tsx): a card
    // background with a border, not the main button's bg-primary.
    const replaceClass = (await page.getByTestId("update-replace").getAttribute("class")) ?? "";
    const outline = /(^|\s)bg-card(\s|$)/.test(replaceClass) && !/(^|\s)bg-primary(\s|$)/.test(replaceClass);
    check(`dev build, ${at}: secondary button "Install v0.1.0 instead" (outline, not the main button)`, replaceText === "Install v0.1.0 instead" && outline, `${JSON.stringify(replaceText)} ${replaceClass}`);
    check(`dev build, ${at}: no sideways scrolling`, !(await overflow(page)));
    await shot(page, "a1-development-build");
    await page.getByTestId("updates-development-details").locator("summary").click();
    const details = await page.getByTestId("updates-development-details").innerText();
    check(`dev build, ${at}: Technical details hold the build and the commit`, details.includes("Build: dev (3f9c2ab)") && details.includes("Commit: 3f9c2ab"), details);
    check(`dev build, ${at}: details open, no sideways scrolling`, !(await overflow(page)));
    await shot(page, "a2-technical-details");
    await page.getByTestId("update-replace").click();
    await page.getByTestId("update-confirm").waitFor();
    const dialog = await page.getByTestId("update-confirm").innerText();
    check(`dev build, ${at}: confirm says it replaces this build with v0.1.0, which may be older`, dialog.includes("Install Sifruno v0.1.0 instead of this development build?") && dialog.includes("replaces the development build on this server with release v0.1.0, which may be older than this build"), dialog.replace(/\s+/g, " "));
    check(`dev build, ${at}: confirm says what the restart does`, dialog.includes("The panel restarts and may not answer for a minute or two.") && dialog.includes("Websites keep running."));
    check(`dev build, ${at}: confirm button is "Install v0.1.0", the safe button has focus`, (await page.getByTestId("update-confirm-start").innerText()).trim() === "Install v0.1.0" && (await page.evaluate(() => document.activeElement?.getAttribute("data-testid"))) === "update-cancel");
    check(`dev build, ${at}: confirm dialog, no sideways scrolling`, !(await overflow(page)));
    await shot(page, "a3-confirm");
    await page.getByTestId("update-cancel").click();
    await page.getByTestId("update-confirm").waitFor({ state: "detached" });
    check(`dev build, ${at}: Not now sends nothing`, posts.length === 0);
    await page.getByTestId("update-replace").click();
    await page.getByTestId("update-confirm-start").click();
    await page.getByTestId("update-running").waitFor();
    check(`dev build, ${at}: confirming sends exactly {tag, replace_development_build: true}`, posts.length === 1 && JSON.stringify(posts[0].body) === JSON.stringify({ tag: "v0.1.0", replace_development_build: true }) && posts[0].csrf === "[redacted]", JSON.stringify(posts));
    check(`dev build, ${at}: the page follows the install ("Updating to Sifruno v0.1.0")`, (await page.getByTestId("update-running").innerText()).includes("Updating to Sifruno v0.1.0…"));
    await shot(page, "a4-running");
    check(`dev build, ${at}: no page errors or console errors`, errors.length === 0, errors.join(" | "));
    console.log(`      stand-in error answers: ${[...new Set(refused)].join(", ") || "none"}`);
    await ctx.close();
  }

  // (a') The server refuses without the field: what happened, why, what to do.
  {
    const { ctx, page, errors, refused } = await open("dev", { post: "refuse" });
    await page.getByTestId("update-replace").click();
    await page.getByTestId("update-confirm-start").click();
    await page.getByTestId("update-confirm-problem").waitFor();
    const problem = await page.getByTestId("update-confirm-problem").innerText();
    check(`refused, ${at}: says what happened, why and what to do`, problem.includes("The update did not start") && problem.includes("cannot tell whether v0.1.0 is newer or older") && problem.includes("Next step:"), problem.replace(/\s+/g, " "));
    check(`refused, ${at}: the request detail sits under Technical details, closed`, await page.getByTestId("update-confirm-problem").locator("details").count() === 1 && !(await page.getByTestId("update-confirm-problem").locator("details").evaluate((d) => d.open)));
    check(`refused, ${at}: no sideways scrolling, no page errors`, !(await overflow(page)) && errors.filter((e) => !/409/.test(e)).length === 0, errors.join(" | "));
    await shot(page, "a5-refused");
    console.log(`      stand-in error answers: ${[...new Set(refused)].join(", ") || "none"}`);
    await ctx.close();
  }

  // (b) A release install with a newer release: unchanged.
  {
    const { ctx, page, errors, posts, refused } = await open("release");
    await page.getByTestId("updates-available").waitFor();
    const text = await body(page);
    check(`release, ${at}: "Sifruno v0.1.0 is installed" and "Sifruno v0.2.0 is available"`, (await page.getByTestId("updates-installed").innerText()) === "Sifruno v0.1.0 is installed" && /Sifruno v0\.2\.0 is available\. The panel restarts during the update; websites keep running\./.test(text));
    check(`release, ${at}: Update now is the main button; no development-build text, no Install instead`, await page.getByTestId("update-now").isEnabled() && await page.getByTestId("update-replace").count() === 0 && await page.getByTestId("updates-development").count() === 0 && !/development build/i.test(text.replace(/How updates work[\s\S]*/, "")));
    check(`release, ${at}: no sideways scrolling`, !(await overflow(page)));
    await shot(page, "b1-release-available");
    await page.getByTestId("update-now").click();
    await page.getByTestId("update-confirm").waitFor();
    const dialog = await page.getByTestId("update-confirm").innerText();
    check(`release, ${at}: confirm text as before`, dialog.includes("Update Sifruno to v0.2.0?") && dialog.includes("The server downloads Sifruno v0.2.0 from GitHub, checks it and installs it.") && !dialog.includes("development build"), dialog.replace(/\s+/g, " "));
    await shot(page, "b2-release-confirm");
    await page.getByTestId("update-confirm-start").click();
    await page.getByTestId("update-running").waitFor();
    check(`release, ${at}: Update now sends exactly {tag}, without the development-build field`, posts.length === 1 && JSON.stringify(posts[0].body) === JSON.stringify({ tag: "v0.2.0" }), JSON.stringify(posts));
    check(`release, ${at}: no page errors or console errors`, errors.length === 0, errors.join(" | "));
    console.log(`      stand-in error answers: ${[...new Set(refused)].join(", ") || "none"}`);
    await ctx.close();
  }
}
await browser.close();
console.log(`\n${pass} PASS, ${fail} FAIL`);
process.exit(fail ? 1 : 0);
