import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { isDeepStrictEqual } from "node:util";
import { chromium, type Browser } from "playwright";
import type { RebootPlan } from "../../src/api/reboot.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const endpoint = "**/api/session/reboot-plan";
const initial = { enabled: true, time: "04:00", days: [1, 3, 5] };
const routerTime = "2026-12-20T09:10:11+08:00";
type PlanUpdate = RebootPlan & { expected: RebootPlan };

async function openPlan(t: TestContext, width = 1280) {
  const page = await browser.newPage({
    viewport: { width, height: 640 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  await page.evaluate(() => { location.hash = "reboot-plan"; });
  const time = page.getByLabel("重启时间", { exact: true });
  assert.equal(await time.inputValue(), initial.time);
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const saved = page.getByText("已保存", { exact: true });
  return { page, time, button, saved };
}

for (const manual of [false, true]) {
  test(manual ? "重启计划核对断连后保留编辑时间, 重新核对只读取计划" : "重启计划保存断连后自动核对已保存的计划", async t => {
    const { page, time, button, saved } = await openPlan(t);

    // 路由器已写入计划, 但浏览器在收到成功响应前断连.
    const methods: string[] = [];
    const writes: PlanUpdate[] = [];
    await page.route(endpoint, route => {
      const req = route.request();
      methods.push(req.method());
      if (req.method() === "PUT") {
        writes.push(req.postDataJSON());
        return route.abort("connectionreset");
      }
      if (manual && methods.length === 2) return route.abort("connectionreset");
      const { enabled, time, days } = writes[0];
      return route.fulfill({ json: { enabled, time, days, routerTime } });
    });

    await time.fill("06:35");
    await button("保存").click();
    if (manual) {
      const retry = button("重新核对");
      await retry.waitFor();
      assert.deepEqual(methods, ["PUT", "GET"]);
      assert.equal(await time.inputValue(), "06:35");
      assert.equal(await page.locator(".plan-summary").count(), 0);
      assert.ok(await time.isDisabled());
      await retry.click();
    }
    await saved.waitFor();
    assert.equal(await page.locator(".next-time").innerText(), "06:35");
    assert.deepEqual(writes, [{ ...initial, time: "06:35", expected: initial }]);
    assert.deepEqual(methods, manual ? ["PUT", "GET", "GET"] : ["PUT", "GET"]);
  });
}

test("导入恢复失败后保留停用草稿, 用户再次保存后更新计划", async t => {
  const { page, button, saved } = await openPlan(t, 320);
  const writes: PlanUpdate[] = [];
  const paused = { ...initial, enabled: false };
  await page.route(endpoint, route => {
    const req = route.request();
    assert.equal(req.method(), "PUT");
    writes.push(req.postDataJSON());
    if (writes.length === 1) return route.fulfill({
      status: 503, headers: { "X-Capybara-Import-Pending": "1", "X-Request-ID": "0123456789abcdef" },
    });
    return route.fulfill({ json: { ...paused, routerTime } });
  });
  await page.locator(".plan-form .switch__control").tap();
  await button("保存").tap();
  await page.getByText(/仍待恢复, 请稍后重试.*0123456789abcdef/).waitFor();
  assert.equal(await page.locator(".plan-form .switch input").isChecked(), false);
  assert.equal(await page.locator(".next-time").innerText(), initial.time);
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  assert.deepEqual(writes, [{ ...paused, expected: initial }]);
  await button("保存").tap();
  await saved.waitFor();
  await page.locator(".plan-summary").getByText("已关闭").waitFor();
  assert.deepEqual(writes, Array(2).fill({ ...paused, expected: initial }));
});

test("断连后计划不一致时更新路由器预览并保留用户编辑", async t => {
  const { page, time, button, saved } = await openPlan(t, 320);
  await time.fill("06:35");
  const methods: string[] = [];
  await page.route(endpoint, route => {
    methods.push(route.request().method());
    if (route.request().method() === "PUT") return route.abort("connectionreset");
    return route.fulfill({ json: { ...initial, time: "05:30", routerTime } });
  });
  await button("保存").click();
  await page.getByText(/计划与提交内容不同/).waitFor();
  assert.equal(await time.inputValue(), "06:35");
  assert.equal(await page.locator(".next-time").innerText(), "05:30");
  assert.equal(await saved.count(), 0);
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await button("还原").click();
  assert.equal(await time.inputValue(), "05:30");
  assert.deepEqual(methods, ["PUT", "GET"]);
});

for (const mobile of [false, true]) {
  test(mobile ? "手机保存旧计划遇到冲突, 重试核对后可还原最新计划" : "手机停用计划后, 电脑保留时间草稿并在用户确认后保存", async t => {
    const editor = await openPlan(t, mobile ? 320 : 1280);
    const other = await openPlan(t, mobile ? 1280 : 320);
    const { page, button, time, saved } = editor;
    const writes: PlanUpdate[] = [];
    let current = initial;
    let reads = 0;
    // 两端已读到同一份计划. 模拟路由器按原计划检查写入, 冲突时返回 412.
    for (const view of [editor, other]) {
      await view.page.route(endpoint, route => {
        const req = route.request();
        if (req.method() === "PUT") {
          const body: PlanUpdate = req.postDataJSON();
          writes.push(body);
          if (!isDeepStrictEqual(body.expected, current)) return route.fulfill({ status: 412 });
          current = { enabled: body.enabled, time: body.time, days: body.days };
        } else {
          reads++;
          if (mobile && reads === 1) return route.fulfill({ status: 503 });
        }
        return route.fulfill({ json: { ...current, routerTime } });
      });
    }

    await time.fill("03:00");
    await other.page.locator(".plan-form .switch__control").tap();
    await other.time.fill("05:30");
    await other.button("周日").tap();
    await other.button("保存").tap();
    await other.saved.waitFor();
    const paused = { enabled: false, time: "05:30", days: [1, 3, 5, 7] };
    const draft = { ...initial, time: "03:00" };
    await button("保存").tap();
    if (mobile) {
      await button("重新核对").waitFor();
      assert.ok(await time.isDisabled());
      assert.equal(reads, 1);
      await button("重新核对").tap();
    }

    const conflict = page.locator(".plan-conflict");
    const enabled = page.locator(".plan-form .switch input");
    await conflict.waitFor();
    if (!mobile) assert.match(await conflict.innerText(), /重启计划已变更/);
    assert.match(await conflict.innerText(), /已关闭.*05:30.*周一.*周三.*周五.*周日/s);
    assert.ok(await conflict.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    assert.equal(await time.inputValue(), draft.time);
    assert.ok(await enabled.isChecked());
    assert.equal(await saved.count(), 0);
    assert.equal(reads, mobile ? 2 : 1);
    assert.deepEqual(writes, [{ ...paused, expected: initial }, { ...draft, expected: initial }]);
    assert.deepEqual(current, paused);
    if (mobile) {
      await button("还原").tap();
      assert.equal(await time.inputValue(), paused.time);
      assert.equal(await enabled.isChecked(), false);
      assert.ok(await button("保存").isDisabled());
      assert.equal(writes.length, 2);
    } else {
      await button("确认保存").click();
      await saved.waitFor();
      assert.deepEqual(writes.slice(2), [{ ...draft, expected: paused }]);
      assert.deepEqual(current, draft);
    }
    await conflict.waitFor({ state: "hidden" });
  });
}
