import { strict as assert } from "node:assert";
import { test } from "node:test";
import { chromium } from "playwright";
import { openRouter } from "./router.ts";

for (const retry of [false, true]) {
  test(`时区冲突保留草稿, ${retry ? "手机重载失败后重试" : "电脑自动读取最新值"}并重新确认`, async t => {
    const browser = await chromium.launch();
    t.after(() => browser.close());
    const zones = ["UTC", "Asia/Shanghai", "Asia/Tokyo"];
    const times = ["2026-12-20T01:10:11Z", "2026-12-20T09:10:11+08:00", "2026-12-20T10:10:11+09:00"];
    const revisions = ["a", "b", "c"].map(value => value.repeat(32));
    const writes: unknown[] = [];
    let current = 0;
    let failRead = false;

    async function open(mobile: boolean) {
      const page = await browser.newPage({
        viewport: { width: mobile ? 320 : 1280, height: 720 }, isMobile: mobile, hasTouch: true, reducedMotion: "reduce",
      });
      page.setDefaultTimeout(5000);
      await openRouter(page);
      await page.route("**/api/session/timezone", route => {
        if (route.request().method() === "PUT") {
          const body = route.request().postDataJSON();
          writes.push(body);
          if (body.revision !== revisions[current]) {
            failRead = retry;
            return route.fulfill({ status: 412 });
          }
          current = zones.indexOf(body.zone);
        } else if (failRead) {
          failRead = false;
          return route.fulfill({ status: 503 });
        }
        return route.fulfill({ json: { current: zones[current], revision: revisions[current], routerTime: times[current], zones } });
      });
      await page.evaluate(() => { location.hash = "system"; });
      const button = (name: string) => page.getByRole("button", { name, exact: true });
      await button("编辑系统时区").waitFor();
      const dialog = page.getByRole("dialog");
      const input = dialog.getByRole("combobox");
      async function choose(zone: string) {
        await button("编辑系统时区").tap();
        await input.fill(zone);
        await page.getByRole("option", { name: zone, exact: true }).tap();
      }
      return { page, dialog, input, button, choose };
    }

    const earlier = await open(retry);
    const later = await open(!retry);
    await earlier.choose(zones[2]);
    await later.choose(zones[1]);
    await later.button("保存").tap();
    await later.dialog.waitFor({ state: "hidden" });
    await earlier.button("保存").tap();
    await earlier.dialog.getByText(/时区已变化.*再次确认/).waitFor();
    if (retry) {
      await earlier.dialog.getByText(/时区加载失败/).waitFor();
      assert.ok(await earlier.input.isDisabled());
      await earlier.button("重新加载").tap();
    }
    await earlier.dialog.getByText("当前时区 Asia/Shanghai").waitFor();
    assert.equal(await earlier.input.inputValue(), zones[2]);
    assert.equal(current, 1);
    assert.equal(writes.length, 2);
    assert.ok(await earlier.dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    await earlier.button("确认保存").tap();
    await earlier.dialog.waitFor({ state: "hidden" });
    await earlier.page.locator(".system-settings").getByText(zones[2], { exact: true }).waitFor();
    assert.deepEqual(writes, [
      { zone: zones[1], revision: revisions[0] }, { zone: zones[2], revision: revisions[0] },
      { zone: zones[2], revision: revisions[1] },
    ]);
  });
}
