import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const revision = "a".repeat(32);
const changed = "b".repeat(32);
const pending = { id: "import", state: "waiting", steps: ["hosts", "hostname", "timezone", "reboot"] };
const imported = { revision, tasks: [pending] };
const empty = { revision: changed, tasks: [] };
const recover = "**/api/session/recovery";
const config = "**/api/session/config";
const wait = { status: 503, headers: { "X-Capybara-Import-Pending": "1" } };

async function settings(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(6500);
  await openRouter(page);
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const visit = () => page.evaluate(() => { location.hash = "settings"; });
  const panel = page.locator(".system-settings").filter({ hasText: "系统恢复" });
  return { page, panel, button, visit };
}

for (const width of [320, 1280]) {
  test(`${width}px 多类恢复任务并存, 冲突后使用最新状态重试并自动恢复迁移入口`, async t => {
    const { page, panel, button, visit } = await settings(t, width);
    const writes: unknown[] = [];
    let state = "waiting", current = revision;
    await page.route(recover, route => {
      const post = route.request().method() === "POST";
      if (post) {
        writes.push(route.request().postDataJSON());
        if (writes.length === 1) {
          current = changed;
          return route.fulfill({ status: 412 });
        }
        state = "running";
      }
      const tasks = state === "done" ? [] : [
        { ...pending, state, steps: current === revision ? pending.steps : ["reboot"] },
        { id: "wifi", state: "blocked" }, { id: "limits", state: "running" }, { id: "update", state: "waiting" },
      ];
      return route.fulfill({ status: post ? 202 : 200, json: { revision: current, tasks } });
    });
    await visit();
    await panel.getByText(/需要还原自定义 host, 设备名, 系统时区, 重启计划/).waitFor();
    await panel.getByText(/手动修改.*记录已损坏/).waitFor();
    await panel.getByText(/数据库快照和临时文件仍待清理/).waitFor();
    await panel.getByText("正在处理", { exact: true }).waitFor();
    assert.ok(await button("导入").isDisabled());
    assert.ok(await button("导出").isDisabled());
    assert.ok(await button("编辑运行端口").isEnabled());
    assert.ok(await panel.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    const retry = panel.locator(".system-row").filter({ hasText: "配置导入" }).getByRole("button", { name: "立即重试" });
    const box = await retry.boundingBox();
    assert.ok(box && box.height >= 32 && box.x >= 0 && box.x + box.width <= width);
    await retry.tap();
    await panel.getByText(/恢复状态已变化/).waitFor();
    await panel.getByText(/需要还原重启计划/).waitFor();
    assert.deepEqual(writes, [{ id: "import", expected: revision }]);
    await retry.tap();
    await panel.locator(".system-row").filter({ hasText: "配置导入" }).getByText("正在处理").waitFor();
    state = "done";
    await panel.waitFor({ state: "hidden" });
    assert.ok(await button("导入").isEnabled());
    assert.ok(await button("导出").isEnabled());
    assert.deepEqual(writes, [{ id: "import", expected: revision }, { id: "import", expected: changed }]);
  });

  test(`${width}px 导入过程中收到待恢复标记, 保留文件并等待重新预览和确认`, async t => {
    const { page, panel, visit, button } = await settings(t, width);
    const file = { name: "x".repeat(80) + ".json", mimeType: "application/json", buffer: Buffer.from('{"version":1}') };
    const actions: unknown[] = [];
    let hold = false;
    await page.route(recover, route => {
      if (route.request().method() === "POST") {
        hold = false;
        return route.fulfill({ status: 202, json: empty });
      }
      return route.fulfill({ json: hold ? imported : empty });
    });
    await page.route(config, route => {
      const req = route.request();
      const preview = req.headers()["x-capybara-preview"];
      actions.push([req.method(), preview]);
      assert.deepEqual(req.postDataBuffer(), file.buffer);
      if (req.method() === "POST") return route.fulfill({ json: {
        revision: actions.length === 1 ? revision : changed, hostname: "Office", timezone: "UTC", port: 8080,
        hosts: 1, deviceNotes: 0, sessionTTLSeconds: 3600, rebootPlan: { enabled: false, time: "04:00", days: [1] },
      } });
      if (preview === revision) {
        hold = true;
        return route.fulfill(wait);
      }
      return route.fulfill({ status: 204 });
    });
    await visit();
    await page.locator('.config-transfer input[type="file"]').setInputFiles(file);
    await button("确认导入").tap();
    await panel.getByText("配置导入", { exact: true }).waitFor();
    await page.locator(".config-transfer").getByText(file.name).waitFor();
    assert.ok(await page.locator(".config-transfer").evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    assert.ok(await button("重新预览").isDisabled());
    await button("立即重试").tap();
    await panel.waitFor({ state: "hidden" });
    assert.deepEqual(actions, [["POST", undefined], ["PUT", revision]]);
    await button("重新预览").tap();
    await button("确认导入").waitFor();
    assert.equal(actions.length, 3);
    await button("确认导入").tap();
    await page.getByText("配置已导入", { exact: true }).waitFor();
    assert.deepEqual(actions.slice(-2), [["POST", undefined], ["PUT", changed]]);
  });
}

test("恢复状态加载失败时仍能编辑端口, 导出遇到待恢复标记后继续保护配置", async t => {
  const { page, panel, visit, button } = await settings(t, 320);
  let reads = 0;
  await page.route(recover, route => ++reads < 3 ? route.fulfill({ status: 503 }) : route.fulfill({ json: imported }));
  await page.route(config, route => route.fulfill(wait));
  await visit();
  await panel.getByText(/系统繁忙/).waitFor();
  assert.ok(await button("编辑运行端口").isEnabled());
  await button("导出").tap();
  await page.getByText(/上次配置导入仍待恢复/).waitFor();
  assert.ok(await button("导入").isDisabled());
  await panel.getByRole("button", { name: "重新加载" }).tap();
  await panel.getByText("配置导入", { exact: true }).waitFor();
  assert.ok(await button("导出").isDisabled());
});

test("后台重试的状态随轮询更新, WiFi 手动配置冲突只在用户确认后复查", async t => {
  const { page, panel, visit, button } = await settings(t, 1280);
  let reads = 0;
  const writes: unknown[] = [];
  await page.route(recover, route => {
    if (route.request().method() === "POST") {
      writes.push(route.request().postDataJSON());
      return route.fulfill({ status: 202, json: empty });
    }
    reads++;
    if (reads === 1) return route.fulfill({ json: { revision, tasks: [{ id: "import", state: "running" }] } });
    return route.fulfill({ json: writes.length ? empty : { revision: changed, tasks: [{ id: "wifi", state: "blocked" }] } });
  });
  await visit();
  await panel.getByText("正在处理").waitFor();
  assert.ok(await button("导出").isDisabled());
  await panel.getByText(/手动修改/).waitFor();
  assert.ok(await button("导出").isEnabled());
  assert.deepEqual(writes, []);
  await panel.getByRole("button", { name: "重新检查" }).tap();
  await panel.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [{ id: "wifi", expected: changed }]);
});

test("导出被中断后立即恢复时提示重新导出, 等待用户再次点击", async t => {
  const { page, visit, button } = await settings(t, 320);
  let exports = 0;
  await page.route(config, route => { exports++; return route.fulfill(wait); });
  await visit();
  await button("导出").tap();
  await page.getByText(/上次导出因配置恢复中断/).waitFor();
  assert.ok(await button("导出").isEnabled());
  assert.equal(exports, 1);
});
