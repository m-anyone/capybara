import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { HostnameUpdate } from "../../src/api/hostname.ts";
import { openRouter, session } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const endpoint = "**/api/session/hostname";
const saved = (hostname: string) => ({ ...session, system: { ...session.system, hostname } });

async function setup(t: TestContext, width = 1280) {
  const page = await browser.newPage({
    viewport: { width, height: 568 }, reducedMotion: "reduce", hasTouch: true, isMobile: width < 980, locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  await page.evaluate(() => { location.hash = "system"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const dialog = page.getByRole("dialog");
  const input = dialog.getByRole("textbox");
  return { page, button, dialog, input };
}

test("设备名读取运行值和持久值, 两者不一致时可直接保存运行值", async t => {
  const { page, button, input, dialog } = await setup(t);
  const writes: HostnameUpdate[] = [];
  await page.route(endpoint, route => {
    const req = route.request();
    if (req.method() === "GET") return route.fulfill({ json: { hostname: "Flint-2", configured: "" } });
    writes.push(req.postDataJSON());
    return route.fulfill({ json: saved("Flint-2") });
  });
  await button("编辑设备名").click();
  await dialog.getByText("已保存名称 未设置").waitFor();
  assert.equal(await input.inputValue(), "Flint-2");
  await button("保存").click();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [{ hostname: "Flint-2", expectedHostname: "Flint-2", expectedConfigured: "" }]);
  assert.equal(await page.locator(".system-row").first().locator("p").innerText(), "Flint-2");
});

test("手机上设备名冲突保留草稿, 重载失败后可重试并核对最新值再保存", async t => {
  const { page, button, input, dialog } = await setup(t, 320);
  const writes: HostnameUpdate[] = [];
  const latest = "a".repeat(63);
  let reads = 0;
  await page.route(endpoint, route => {
    const req = route.request();
    if (req.method() === "GET") {
      reads++;
      if (reads === 2) return route.fulfill({ status: 503 });
      const hostname = reads === 1 ? "OpenWrt" : latest;
      return route.fulfill({ json: { hostname, configured: hostname } });
    }
    writes.push(req.postDataJSON());
    return writes.length === 1 ? route.fulfill({ status: 412 }) : route.fulfill({ json: saved("My-Router") });
  });
  await button("编辑设备名").tap();
  await input.fill("My-Router");
  await button("保存").tap();
  await button("重新加载").tap();
  await dialog.getByText(/加载失败/).waitFor();
  assert.equal(await input.inputValue(), "My-Router");
  assert.equal(await input.isEditable(), false);
  await button("重新加载").tap();
  await dialog.getByText("当前运行名称 " + latest).waitFor();
  assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  assert.equal(await input.inputValue(), "My-Router");
  assert.equal(writes.length, 1);
  await button("保存").tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [
    { hostname: "My-Router", expectedHostname: "OpenWrt", expectedConfigured: "OpenWrt" },
    { hostname: "My-Router", expectedHostname: latest, expectedConfigured: latest },
  ]);
  assert.equal(await page.locator(".system-row").first().locator("p").innerText(), "My-Router");
});

test("设备名保存断连或待确认时锁定原值和目标, 用户重试成功后更新系统页", async t => {
  const { page, button, input, dialog } = await setup(t);
  const writes: HostnameUpdate[] = [];
  let reads = 0;
  await page.route(endpoint, route => {
    const req = route.request();
    if (req.method() === "GET") {
      reads++;
      return route.fulfill({ json: { hostname: "OpenWrt", configured: "Old" } });
    }
    writes.push(req.postDataJSON());
    if (writes.length === 1) return route.abort("connectionreset");
    if (writes.length === 2) return route.fulfill({ status: 409 });
    return route.fulfill({ json: saved("My-Router") });
  });
  await button("编辑设备名").click();
  await input.fill("My-Router");
  await button("保存").click();
  for (const count of [1, 2]) {
    await dialog.getByText(/待确认/).waitFor();
    assert.equal(await input.inputValue(), "My-Router");
    assert.equal(await input.isEditable(), false);
    assert.equal(writes.length, count);
    await button("重试").click();
  }
  await dialog.waitFor({ state: "hidden" });
  assert.equal(reads, 1);
  assert.deepEqual(writes, Array(3).fill({ hostname: "My-Router", expectedHostname: "OpenWrt", expectedConfigured: "Old" }));
  assert.equal(await page.locator(".system-row").first().locator("p").innerText(), "My-Router");
});

test("设备名编辑读取时会话过期返回登录", async t => {
  const { page, button } = await setup(t);
  await page.route(endpoint, route => route.fulfill({ status: 401 }));
  await button("编辑设备名").click();
  await page.getByLabel("root 密码").waitFor();
});
