// Security, Firewall and sign-in blocking in a browser, run by
// `proof.sh security-ban` against the panel installed in the dev VM with
// --protect-signins, after security-ban.guest.sh ssh-ban has blocked
// 10.89.0.2 from SSH. The admin finds the page under Security, sees the
// firewall, sign-in blocking and the blocked address, and unblocks it after
// the confirmation. It signs in with the operator access key through the
// SSH tunnel and prints no key or cookie. The installed panel takes changes
// only from its own address, so the browser opens that address, and its
// connections to it go to the tunnel.
//   node security-ban.qa.mjs <tunnel> <key-file> <out-dir> [chrome-executable]
import { mkdirSync, readFileSync } from "node:fs";
import { request } from "node:http";
import { join } from "node:path";
import { chromium } from "playwright";

const [tunnel, keyFile, outDir, chrome] = process.argv.slice(2);
const origin = "http://127.0.0.1:8080";
mkdirSync(outDir, { recursive: true });
const blockedAddress = "10.89.0.2";
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const step = (title) => console.log(`\n## ${title}`);
const errors = [];

class Client {
  constructor() { this.cookie = ""; this.csrf = ""; }
  // The panel takes a change only with its own address as Host, which fetch
  // does not let a caller set.
  async call(method, path, body) {
    const to = new URL(tunnel + path);
    const headers = { Host: new URL(origin).host, "Content-Type": "application/json", Origin: origin, ...(this.cookie ? { Cookie: this.cookie, "X-CSRF-Token": this.csrf } : {}) };
    const { status, cookies, text } = await new Promise((resolve, reject) => {
      const sent = request({ host: to.hostname, port: to.port, path: to.pathname + to.search, method, headers }, (answer) => {
        let text = "";
        answer.setEncoding("utf8").on("data", (part) => { text += part; }).on("error", reject).on("end", () => resolve({ status: answer.statusCode, cookies: answer.headers["set-cookie"] ?? [], text }));
      });
      sent.on("error", reject).end(method === "GET" ? undefined : JSON.stringify(body ?? {}));
    });
    if (cookies[0]) this.cookie = cookies[0].split(";")[0];
    let value = {};
    try { value = JSON.parse(text); } catch { /* no JSON: the status says enough */ }
    if (value?.csrf_token) this.csrf = value.csrf_token;
    return { status, value };
  }
}

// Light and dark, left to right and right to left, at a desktop's and a
// phone's width: nothing runs out at the side.
async function shoot(page, name) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, dir]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = dir; }, [theme === "dark", dir]);
    await page.waitForTimeout(250);
    const label = `${width}-${theme}-${dir}-${name}`;
    if (await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('[role="dialog"]')].some((e) => e.scrollWidth > e.clientWidth + 1))) wide.push(label);
    if ((theme === "light") === (dir === "ltr")) await page.screenshot({ path: join(outDir, `${label}.png`), fullPage: true });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1440 and 390 px, light and dark, both directions`, wide.length === 0, wide.join(", "));
}

const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", `--host-resolver-rules=MAP ${new URL(origin).host} ${new URL(tunnel).host}`] });
try {
  step("1. The admin opens Security, Firewall");
  const admin = new Client();
  check("the access key signs in on the server", (await admin.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const at = admin.cookie.indexOf("=");
  const [name, value] = [admin.cookie.slice(0, at), admin.cookie.slice(at + 1)];
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await context.addCookies([{ name, value, url: origin }]);
  const page = await context.newPage();
  page.setDefaultTimeout(120_000);
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422)\b/.test(m.text())) errors.push(m.text()); });
  await page.goto(`${origin}/security`);
  const entry = page.getByTestId("nav-firewall").first();
  await page.waitForLoadState("networkidle");
  check("the menu has Firewall under Security", await entry.count() === 1);
  if (await entry.isVisible()) await entry.click(); else await page.goto(`${origin}/security/firewall`);
  await page.getByTestId("security-firewall-page").waitFor();
  check("it opens the page", new URL(page.url()).pathname === "/security/firewall");
  const by = (id) => page.getByTestId(id);
  check("the firewall is on, with what it lets in", (await by("security-firewall").getAttribute("data-running")) === "true" && (await by("security-firewall-open").innerText()).includes("SSH"));
  check("sign-in blocking is on, with its rule and what it covers", (await by("security-blocking").getAttribute("data-on")) === "true" && /5 failed sign-ins within 10 minutes block the address for 1 hour/.test(await by("security-blocking").innerText()));
  check("it says email sign-ins and IPv6 addresses are not covered yet", (await by("security-blocking").innerText()).includes("Email sign-ins and IPv6 addresses are not covered yet"));
  check("it names this server's own addresses, and says that it cannot tell the address of an admin on the server itself", (await by("security-server-addresses").innerText()).includes("10.89.0.1") && /You reach the panel from this server itself, .* Add the address you connect to SSH from to the list below\.$/.test(await by("security-your-address").innerText()));

  step("2. The address blocked from SSH is listed");
  const row = page.locator(`[data-testid="security-blocked-row"][data-address="${blockedAddress}"][data-service="ssh"]`);
  check("10.89.0.2 is listed as blocked from SSH and SFTP, with since and until", await row.count() === 1 && /SSH and SFTP · since .* · until /.test(await row.innerText()), await by("security-blocked").innerText());
  await shoot(page, "firewall-page");

  step("3. Unblock, after the confirmation");
  await row.getByTestId("security-unblock").click();
  await by("security-unblock-confirm").waitFor();
  check("the confirmation names the address and what happens next", (await by("security-unblock-confirm").innerText()).includes(blockedAddress));
  await shoot(page, "unblock-confirm");
  await by("security-unblock-cancel").click();
  check("Not now changes nothing", await row.count() === 1 && (await admin.call("GET", "/api/v1/security")).value.blocked?.some((r) => r.address === blockedAddress));
  await row.getByTestId("security-unblock").click();
  const answer = page.waitForResponse((r) => r.url().endsWith("/api/v1/security/unblock"));
  await by("security-unblock-confirm-button").click();
  check("Unblock is answered with the new list", (await answer).status() === 200);
  await row.waitFor({ state: "detached" });
  check("the row is gone, and the page says the address can sign in again", await page.getByText(`${blockedAddress} can sign in to SSH and SFTP again.`).isVisible());
  check("the server no longer lists it", !(await admin.call("GET", "/api/v1/security")).value.blocked?.some((r) => r.address === blockedAddress && r.service === "ssh"));
  await shoot(page, "unblocked");

  step("4. Technical details");
  await page.getByText("Technical details", { exact: true }).click();
  check("Technical details names the jails and the files", /jails .*sifruno-sshd/.test(await by("security-technical").innerText()) && (await by("security-technical").innerText()).includes("/etc/fail2ban/jail.d/sifruno-signins.local"));
  check("no page error", errors.length === 0, errors.join(" | "));
} catch (error) {
  check("the browser's part ran to the end", false, error.message);
} finally {
  await browser.close();
}
process.exit(failed ? 1 : 0);
