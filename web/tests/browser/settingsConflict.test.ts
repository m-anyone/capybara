import { strict as assert } from "node:assert";
import { test } from "node:test";
import { chromium } from "playwright";
import { openRouter } from "./router.ts";

test("手机保存运行端口时发现另一端已切换, 重新加载后按最新端口确认", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({
    viewport: { width: 320, height: 844 }, isMobile: true, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
  });
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const dialog = page.getByRole("dialog");
  const writes: unknown[] = [];
  let port = 8080;
  await page.route("**/api/session/settings", route => {
    if (route.request().method() === "PUT") {
      const body = route.request().postDataJSON();
      writes.push(body);
      if (body.expectedPort !== port) return route.fulfill({ status: 412 });
      port = body.port;
    }
    return route.fulfill({ json: { port, fixed: false } });
  });
  await page.evaluate(() => { location.hash = "settings"; });
  const input = dialog.getByRole("textbox");
  await button("编辑运行端口").tap();
  assert.equal(await input.inputValue(), "8080");
  await input.fill("9090");
  port = 8888;
  await button("保存").tap();
  await dialog.getByRole("alert").getByText(/端口已变化.*重新加载/).waitFor();
  assert.equal(await input.isEditable(), false);
  assert.equal(await button("保存").count(), 0);
  await button("重新加载").tap();
  await page.locator(".system-settings").getByText("8888", { exact: true }).waitFor();
  assert.equal(writes.length, 1);
  await button("编辑运行端口").tap();
  assert.equal(await input.inputValue(), "8888");
  await input.fill("9090");
  await button("保存").tap();
  await dialog.getByRole("link", { name: "http://capybara.test:9090/#settings" }).waitFor();
  assert.deepEqual(writes, [{ port: 9090, expectedPort: 8080 }, { port: 9090, expectedPort: 8888 }]);
});
