import { strict as assert } from "node:assert";
import { after, before, test } from "node:test";
import { chromium, type Browser } from "playwright";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

for (const width of [320, 1280]) {
  test(`${width}px 开发版只显示版本信息, 正式版可打开重启确认框`, async t => {
    const page = await browser.newPage({
      viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
    });
    t.after(() => page.close());
    page.setDefaultTimeout(5000);
    await openRouter(page);
    const row = page.locator(".system-row").filter({ hasText: "版本更新" });
    const methods: string[] = [];
    const endpoint = "**/api/session/update";
    await page.evaluate(() => { location.hash = "settings"; });
    await row.getByRole("button", { name: "重启更新" }).tap();
    await page.getByRole("dialog").getByText(/确认安装 1\.0\.1/).waitFor();

    // 旧服务可能已经检查或下载过正式版, 也可能在重启后回退到开发版.
    for (const json of [
      { current: "", state: "idle", supported: false },
      { current: "", state: "available", supported: true, latest: "1.0.1" },
      { current: "", state: "ready", supported: true, latest: "1.0.1" },
      { current: "", state: "failed", supported: false, reason: "rollback" },
    ]) {
      await page.route(endpoint, route => {
        methods.push(route.request().method());
        return route.fulfill({ json });
      });
      await page.reload();
      const status = row.getByRole("status").filter({ hasText: "开发版" });
      await status.waitFor();
      assert.match(await status.innerText(), /在线更新仅适用于正式版/);
      if (json.reason === "rollback") assert.match(await status.innerText(), /已自动恢复原版本$/);
      assert.equal(await row.getByRole("button").count(), 0);
      assert.equal(await row.getByRole("link").count(), 0);
      assert.ok(await row.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
      await page.unroute(endpoint);
    }
    assert.deepEqual(methods, ["GET", "GET", "GET", "GET"]);
  });
}
