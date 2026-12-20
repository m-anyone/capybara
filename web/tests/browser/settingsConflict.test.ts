import { strict as assert } from "node:assert";
import { test, type TestContext } from "node:test";
import { chromium } from "playwright";
import { openRouter } from "./router.ts";

async function settings(t: TestContext, width: number) {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({
    viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
  });
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const visit = () => page.evaluate(() => { location.hash = "settings"; });
  return { page, button, visit, dialog: page.getByRole("dialog") };
}

test("手机保存运行端口时发现另一端已切换, 重新加载后按最新端口确认", async t => {
  const { page, button, visit, dialog } = await settings(t, 320);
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
  await visit();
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

test("导入时配置变化, 原文件重新预览失败后可重试, 再次确认使用新版本", async t => {
  const { page, button, visit, dialog } = await settings(t, 1280);
  const summary = {
    hostname: "Office-Router", timezone: "Asia/Shanghai", port: 8080, hosts: 0, deviceNotes: 0,
    sessionTTLSeconds: 259200, rebootPlan: { enabled: false, time: "04:00", days: [1, 7] },
  };
  const { hostname, timezone, port, sessionTTLSeconds, rebootPlan } = summary;
  const file = Buffer.from(JSON.stringify({
    format: "capybara", version: 1, hostname, timezone, hosts: [],
    app: { sessionTTLSeconds, port, rebootPlan, deviceNotes: [] },
  }));
  const original = "a".repeat(32), changed = "b".repeat(32);
  let revision = original;
  let failPreview = false;
  const requests: unknown[] = [];
  await page.route("**/api/session/config", route => {
    const req = route.request();
    assert.deepEqual(req.postDataBuffer(), file);
    const token = req.headers()["x-capybara-preview"];
    requests.push([req.method(), token]);
    if (req.method() === "POST") {
      if (failPreview) return route.fulfill({ status: 503 });
      return route.fulfill({ json: { ...summary, revision } });
    }
    return route.fulfill({ status: token === revision ? 204 : 412 });
  });
  await visit();
  await page.locator('.config-transfer input[type="file"]').setInputFiles({
    name: "backup.json", mimeType: "application/json", buffer: file,
  });
  await dialog.getByText(hostname, { exact: true }).waitFor();
  await dialog.getByText(String(port), { exact: true }).waitFor();
  await dialog.getByText("会话闲置超时", { exact: true }).waitFor();
  await dialog.getByText("3 天", { exact: true }).waitFor();
  revision = changed;
  await button("确认导入").tap();
  await dialog.getByRole("alert").getByText(/配置已变化.*重新预览/).waitFor();
  assert.equal(await button("确认导入").count(), 0);
  failPreview = true;
  await button("重新预览").tap();
  await dialog.getByRole("alert").getByText(/暂时无法执行配置迁移/).waitFor();
  assert.equal(await button("确认导入").count(), 0);
  failPreview = false;
  await button("重新预览").tap();
  await button("确认导入").waitFor();
  await dialog.getByText("backup.json", { exact: true }).waitFor();
  assert.deepEqual(requests, [["POST", undefined], ["PUT", original], ["POST", undefined], ["POST", undefined]]);
  await button("确认导入").tap();
  await dialog.getByText("配置已导入", { exact: true }).waitFor();
  await dialog.getByText("卡皮巴拉配置已应用. 点击完成刷新页面.", { exact: true }).waitFor();
  assert.equal(requests.length, 5);
  assert.deepEqual(requests.at(-1), ["PUT", changed]);
});
