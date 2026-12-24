// Run against a fresh synthetic instance. No external origin is allowed.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const origin = "http://127.0.0.1:18764";
async function test(browser) {
  const page = await browser.newPage({ viewport: {width:393, height:852} });
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  await page.route("**/*", route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort());
  page.setDefaultTimeout(4500);
  const click = text => page.getByText(text, {exact:true}).click();
  const wait = text => page.getByText(text, {exact:true}).waitFor();
  const shot = async name => {
    if (process.env.REVIEW_SCREENSHOTS) await page.screenshot({path:process.env.REVIEW_SCREENSHOTS + "/" + name + ".png",fullPage:true});
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  };
  await page.goto(origin);
  await page.getByLabel("Ключ демо").fill(process.env.REVIEW_DEMO_TOKEN);
  await click("Войти");
  await page.locator("summary[aria-label=Меню]").click();
  await shot("menu");
  await click("Уточнения");
  const progress = n => wait("Ответов сегодня · "+n);
  const title = () => page.locator("#question").innerText();
  await progress(0);
  assert.equal(await page.locator("progress").count(),0);
  const first = await title();
  await click("Настройки демо");
  await page.getByLabel("Источники недоступны").check();
  await wait("Ответы будут отправлены при подключении");
  await click("Не знаю");
  await progress(1);
  await page.reload();
  await progress(1);
  assert.notEqual(await title(), first);
  await wait("Ожидают подтверждения источника · 1");
  await shot("pending");
  await click("Настройки демо");
  await page.getByLabel("Источники недоступны").uncheck();
  await page.locator("#pending:empty").waitFor({timeout:9000,state:"attached"});
  await click("Настройки демо");
  await click("↶ Отменить");
  await progress(0);
  assert.equal(await title(),first);
  for (const action of ["Пропустить","До завтра"]) {
    await click(action);
    await page.waitForFunction(t => document.querySelector("#question").innerText !== t, first);
    await progress(0);
    await click("↶ Отменить");
    await page.waitForFunction(t => document.querySelector("#question").innerText === t, first);
  }
  const ops = new Set();
  const photos = new Set();
  let noteCount = 0;
  let retried = false;
  const draft = page.getByLabel("Свой ответ");
  const modal = page.getByRole("dialog");
  for(let n=1;n<=15;n++){
    await page.locator("#card").waitFor();
    const question = await title();
    const gallery = await page.locator("#source").innerText() === "Галерея";
    const links = page.locator("#notes button");
    assert.equal(await links.count(), question === "Речь об одном парке?" ? 2 : 1);
    const hasDraft = await draft.isVisible();
    if (hasDraft) await draft.fill("Проверка черновика");
    if (gallery) {
      const photo = page.locator(".preview img");
      await photo.waitFor();
      assert(await photo.evaluate(i => i.naturalWidth >= 1000));
      photos.add(await photo.getAttribute("src"));
      if (question === "Где сделан этот снимок?") await shot("photo-card");
      await photo.click();
      await modal.locator("img").waitFor();
      await modal.getByLabel("Изменить масштаб").click();
      assert(await modal.locator("#material-body").evaluate(x => x.scrollWidth > x.clientWidth));
      await click("Закрыть");
      await photo.waitFor();
    } else {
      assert.equal(await page.locator(".preview").count(),0);
    }
    for (const link of await links.all()) {
      if (!retried) {
        await page.route("**/api/evidence/note/*", route => route.fulfill({status:503}), {times:1});
      }
      const date = (await link.innerText()).split(" · ")[1];
      await link.click();
      if (!retried) {
        await modal.getByText("Повторить").click();
        retried = true;
      }
      const excerpt = await link.evaluate(b => b.previousElementSibling.innerText);
      await modal.locator("mark").waitFor();
      assert.equal(await modal.locator("mark").innerText(),excerpt);
      assert((await modal.locator("#material-title").innerText()).includes(date));
      assert((await modal.locator("#material-body").innerText()).length > excerpt.length);
      if (question === "Вера была на встрече?") await shot("diary-full");
      await page.keyboard.press("Escape");
      await modal.waitFor({state:"hidden"});
      noteCount++;
    }
    if (hasDraft) {
      assert.equal(await draft.inputValue(),"Проверка черновика");
      await draft.fill("");
    }
    await progress(n-1);
    assert.equal(await title(), question);
    if (question === "Вера была на встрече?") await shot("person-card");
    if (await page.locator("#map").isVisible()) {
      await shot("choice");
      await page.setViewportSize({width:1150,height:890});
      await shot("wide");
      await page.setViewportSize({width:393,height:852});
    }
    const outcome = page.locator("#outcomes button").first();
    if (await outcome.isVisible()) {
      const label = await outcome.innerText();
      if (label === "Ни с кем не виделся") await shot("none");
      if ((await title()).includes("Где сделан") && (await page.locator("#context").innerText()).includes("Загрузки")) await shot("na");
      ops.add(label);
      await outcome.click();
    } else if (await page.locator("#options button").count()) {
      ops.add("answer");
      await page.locator("#options button").first().click();
    } else {
      ops.add("text");
      await page.getByLabel("Свой ответ").fill("Пристань");
      await click("Ответить");
    }
    await progress(n);
  }
  assert.equal(photos.size,5);
  assert.equal(noteCount,16);
  assert.deepEqual(ops,new Set(["answer","text","Место неприменимо","Ни с кем не виделся"]));
  await wait("Пока вопросов нет");
  await shot("end");
  assert.deepEqual(errors,[]);
  console.log("Review demo passed");
}
(async () => {
  const browser = await chromium.launch({executablePath:process.env.CHROME_BIN});
  try { await test(browser); } finally { await browser.close(); }
})().catch(err => {console.error(err); process.exitCode = 1;});
