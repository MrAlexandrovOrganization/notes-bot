// Explicit, read-only browser check. No screenshots, traces, action requests or text output.
const {chromium} = require("playwright");
const fs = require("node:fs");
const path = require("node:path");
const os = require("node:os");
const origin = "http://127.0.0.1:18765";
async function check(browser) {
  const page = await browser.newPage({viewport:{width:393, height:852},serviceWorkers:"block"});
  page.setDefaultTimeout(20000);
  await page.route("**/*", route => {
    const req = route.request();
    if (new URL(req.url()).origin !== origin || req.method() !== "GET") return route.abort();
    return route.continue();
  });
  await page.goto(origin);
  const key = fs.readFileSync(path.join(os.homedir(),".local/share/notes-review-diary/key"),"utf8").trim();
  await page.locator("#key").fill(key);
  await page.locator("#unlock button").click();
  await page.locator("#notes blockquote").waitFor();
  const valid = await page.evaluate(() =>
    !document.querySelector("#other").getClientRects().length &&
    document.querySelectorAll("#options button").length === 4 &&
    document.querySelector("#outcomes button").textContent === "Без тега" &&
    document.documentElement.scrollWidth <= innerWidth);
  if (!valid) throw new Error();
  const count = await page.locator("#count").innerText();
  await page.locator("#notes button").click();
  await page.locator("#material-body mark").waitFor();
  if (!await page.evaluate(() => document.querySelector("#material-body mark").textContent ===
      document.querySelector("#notes blockquote").textContent)) throw new Error();
  await page.locator("#close-material").click();
  if (count !== await page.locator("#count").innerText()) throw new Error();
  await page.locator("#leave").click();
  await page.locator("#key").waitFor();
  console.log("Diary login, options, excerpt, original, return and logout passed");
}
(async () => {
  const browser = await chromium.launch({executablePath:process.env.CHROME_BIN});
  try { await check(browser); } finally { await browser.close(); }
})().catch(() => {console.error("Diary UI check failed"); process.exitCode = 1;});
