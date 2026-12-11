// The probe: sections A to G of docs/proofs/ux-alerts/u01-alerts/alerts-proof.mjs
// (its lines 210 to 457) replaced by this loop; the rest of the script unchanged.
// REPS sets how many times it runs.
// ---- PROBE: the server refuses the address; where is focus, and when? -------------
for (let rep = 0; rep < Number(process.env.REPS || 20); rep += 1) {
  const tag = `probe #${rep}`;
  const s = scenario(`probe-${rep}`);
  const { context, page } = await open(s, 390, "/settings", "alerts-webhook-input");
  const input = page.getByTestId("alerts-webhook-input");
  await page.evaluate(() => {
    window.__flog = [];
    const name = (el) => el ? (el.getAttribute?.("data-testid") || el.tagName) : "null";
    for (const type of ["focusin", "focusout"]) document.addEventListener(type, (e) => window.__flog.push(`${Math.round(performance.now())} ${type} ${name(e.target)} rel=${name(e.relatedTarget)}`), true);
    const el = document.querySelector('[data-testid="alerts-webhook-input"]');
    new MutationObserver(() => window.__flog.push(`${Math.round(performance.now())} input disabled=${el.disabled}`)).observe(el, { attributes: true, attributeFilter: ["disabled"] });
  });
  s.save = "refuse-webhook";
  await input.fill(hook);
  await page.evaluate(() => window.__flog.push(`${Math.round(performance.now())} ---- click Save`));
  await page.getByTestId("alerts-save").click();
  await page.getByTestId("alerts-webhook-error").filter({ hasText: "was not saved" }).waitFor({ timeout: 10000 });
  const at0 = await testId(page);
  await page.waitForTimeout(1000);
  const at1000 = await testId(page);
  console.log(`PROBE ${tag}: at once=${at0} after 1000ms=${at1000}`);
  console.log((await page.evaluate(() => window.__flog)).map((l) => "    " + l).join("\n"));
  await context.close();
}
