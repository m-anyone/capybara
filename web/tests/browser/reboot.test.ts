import { strict as assert } from "node:assert";
import { after, before, test } from "node:test";
import { chromium, type Browser } from "playwright";
import type { RebootPlan } from "../../src/api/reboot.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

for (const manual of [false, true]) {
  test(manual ? "重启计划核对断连后保留编辑时间, 重新核对只读取计划" : "重启计划保存断连后自动核对已保存的计划", async t => {
    const page = await browser.newPage({ reducedMotion: "reduce", locale: "zh-CN" });
    t.after(() => page.close());
    page.setDefaultTimeout(5000);
    await openRouter(page);
    await page.evaluate(() => { location.hash = "reboot-plan"; });
    const time = page.getByLabel("重启时间", { exact: true });
    assert.equal(await time.inputValue(), "04:00");

    // 路由器已写入计划, 但浏览器在收到成功响应前断连.
    const methods: string[] = [];
    let saved: RebootPlan | undefined;
    await page.route("**/api/session/reboot-plan", route => {
      const req = route.request();
      methods.push(req.method());
      if (req.method() === "PUT") {
        saved = req.postDataJSON();
        return route.abort("connectionreset");
      }
      if (manual && methods.length === 2) return route.abort("connectionreset");
      return route.fulfill({ json: { ...saved, routerTime: "2026-12-20T09:10:11+08:00" } });
    });

    await time.fill("06:35");
    await page.getByRole("button", { name: "保存", exact: true }).click();
    if (manual) {
      const retry = page.getByRole("button", { name: "重新核对", exact: true });
      await retry.waitFor();
      assert.deepEqual(methods, ["PUT", "GET"]);
      assert.equal(await time.inputValue(), "06:35");
      assert.equal(await page.locator(".plan-summary").count(), 0);
      assert.ok(await time.isDisabled());
      await retry.click();
    }
    await page.getByText("已保存", { exact: true }).waitFor();
    assert.equal(await page.locator(".next-time").innerText(), "06:35");
    assert.deepEqual(saved, { enabled: true, time: "06:35", days: [1, 3, 5] });
    assert.deepEqual(methods, manual ? ["PUT", "GET", "GET"] : ["PUT", "GET"]);
  });
}

test("断连后计划不一致时更新路由器预览并保留用户编辑", async t => {
  const page = await browser.newPage({ viewport: { width: 320, height: 640 }, reducedMotion: "reduce", locale: "zh-CN" });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  await page.evaluate(() => { location.hash = "reboot-plan"; });
  const time = page.getByLabel("重启时间", { exact: true });
  await time.fill("06:35");
  const methods: string[] = [];
  await page.route("**/api/session/reboot-plan", route => {
    methods.push(route.request().method());
    if (route.request().method() === "PUT") return route.abort("connectionreset");
    return route.fulfill({ json: {
      time: "05:30", enabled: true, days: [1, 3, 5], routerTime: "2026-12-20T09:10:11+08:00",
    } });
  });
  await page.getByRole("button", { name: "保存", exact: true }).click();
  await page.getByText(/计划与提交内容不同/).waitFor();
  assert.equal(await time.inputValue(), "06:35");
  assert.equal(await page.locator(".next-time").innerText(), "05:30");
  assert.equal(await page.getByText("已保存", { exact: true }).count(), 0);
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await page.getByRole("button", { name: "还原", exact: true }).click();
  assert.equal(await time.inputValue(), "05:30");
  assert.deepEqual(methods, ["PUT", "GET"]);
});
