import { strict as assert } from "node:assert";
import { test } from "node:test";
import { chromium } from "playwright";
import { openRouter } from "./router.ts";

test("调试时段已被另一端重开, 关闭冲突后等待刷新成功再允许确认", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({
    viewport: { width: 320, height: 844 }, hasTouch: true, isMobile: true, reducedMotion: "reduce", locale: "zh-CN",
  });
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const first = "2026-12-20T10:05:00.123456789Z";
  const next = "2026-12-20T10:30:00.123456789Z";
  const serverTime = "2026-12-20T10:00:00.123456789Z";
  let debugUntil: string | null = first;
  let failReload = false;
  const writes: unknown[] = [];
  await page.route("**/api/session/logs", route => {
    if (route.request().method() === "GET") {
      if (failReload) return route.fulfill({ status: 503 });
      return route.fulfill({ json: { serverTime, debugUntil, entries: [] } });
    }
    const body = route.request().postDataJSON();
    writes.push(body);
    if (body.expectedDebugUntil !== debugUntil) return route.fulfill({ status: 412 });
    debugUntil = null;
    return route.fulfill({ json: { serverTime, debugUntil } });
  });
  await page.evaluate(() => { location.hash = "logs"; });
  const panel = page.locator(".log-list");
  const toggle = panel.locator(".switch__control");
  const input = panel.locator(".switch input");
  await panel.getByText(/剩余/).waitFor();
  await page.getByText("自动刷新", { exact: true }).tap();
  debugUntil = next;
  failReload = true;
  await toggle.tap();
  await panel.getByRole("alert").getByText(/调试日志状态已变化/).waitFor();
  const reload = panel.getByRole("button", { name: "重新加载" });
  await reload.waitFor();
  assert.ok(await input.isDisabled());
  assert.equal(writes.length, 1);
  failReload = false;
  await reload.tap();
  await panel.getByText(/剩余 (30:00|29:)/).waitFor();
  assert.equal(writes.length, 1);
  await toggle.tap();
  await panel.getByText("30 分钟", { exact: true }).waitFor();
  assert.deepEqual(writes, [
    { debug: false, expectedDebugUntil: first },
    { debug: false, expectedDebugUntil: next },
  ]);
});
