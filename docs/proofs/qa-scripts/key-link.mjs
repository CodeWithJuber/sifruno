// Repro: on the panel's sign-in form, one click on "Sign in with the server's
// access key instead" at each width; does the access-key form open?
//   node key-link.mjs <origin> <chrome> [screenshot-dir]
import { chromium } from "playwright";
const [origin, chrome, shots] = process.argv.slice(2);
const browser = await chromium.launch({ headless: true, executablePath: chrome });
for (const width of [390, 768, 1440]) {
  const page = await browser.newPage({ viewport: { width, height: 844 } });
  await page.goto(origin + "/websites");
  await page.getByTestId("admin-sign-in").waitFor();
  await page.waitForTimeout(500);
  const link = page.getByRole("button", { name: "Sign in with the server's access key instead", exact: true });
  const before = await link.boundingBox();
  const focused = await page.evaluate(() => document.activeElement?.id ?? "");
  if (shots && width === 390) await page.screenshot({ path: `${shots}/390-sign-in-before-click.jpg`, type: "jpeg", quality: 80 });
  await link.click();
  const opened = await page.getByTestId("key-sign-in").waitFor({ timeout: 3000 }).then(() => true, () => false);
  const after = opened ? null : await link.boundingBox();
  if (shots && width === 390) await page.screenshot({ path: `${shots}/390-sign-in-after-one-click.jpg`, type: "jpeg", quality: 80 });
  console.log(`${width} px: focus on ${focused || "nothing"}; one click ${opened ? "opened the access-key form" : `did nothing; "Enter your username." shown: ${await page.getByText("Enter your username.", { exact: true }).count() > 0}; the link moved from y ${before.y} to y ${after.y}`}`);
  if (!opened) {
    await link.click();
    console.log(`${width} px: a second click ${await page.getByTestId("key-sign-in").waitFor({ timeout: 3000 }).then(() => "opened the access-key form", () => "did nothing too")}`);
  }
  await page.close();
}
await browser.close();
