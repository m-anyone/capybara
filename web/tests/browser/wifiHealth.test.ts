import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { simulateWiFi } from "../../dev/wifiSimulation.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function openHealth(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: width === 320 ? 568 : 800 },
    hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const api = simulateWiFi();
  const config = (await api.loadWiFi())!;
  config.networks[0].ssid = "青青草原";
  await page.route("**/api/session/wifi", route => route.fulfill({ json: config }));
  await page.evaluate(() => { location.hash = "wifi"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const check = button("青青草原 健康检查");
  await check.waitFor();
  const dialog = page.getByRole("dialog", { name: "WiFi 健康检查" });
  return { page, api, config, button, check, dialog };
}

const path = "**/api/session/wifi-health";

for (const width of [320, 1280]) {
  test(`${width}px 点击后检查双频 WiFi, 显示独立故障, 复制并重试`, async t => {
    const { page, api, config, button, check, dialog } = await openHealth(t, width);
    const attempts: unknown[] = [];
    api.set5GHzState("failed");
    await page.route(path, async route => {
      attempts.push(route.request().postDataJSON());
      const checks = await api.checkWiFiHealth(config.networks[0]);
      return route.fulfill({ json: { checks } });
    });
    assert.equal(await dialog.count(), 0);
    assert.ok((await check.boundingBox())!.height >= 40);
    await check.tap();
    await dialog.getByText("1 项异常").waitFor();
    await dialog.getByText("青青草原").waitFor();
    await dialog.getByText("5 GHz 无线").waitFor();
    await dialog.getByText("DHCP 地址分配").waitFor();
    assert.equal(await dialog.getByRole("listitem").count(), 7);
    assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth));
    await button("复制结果").tap();
    await button("已复制").waitFor();
    api.set5GHzState("running");
    await button("重新检查").tap();
    await dialog.getByText("路由器检查通过").waitFor();
    assert.equal(await dialog.getByText("异常", { exact: true }).count(), 0);
    await dialog.getByText(/请用设备连接此 WiFi/).scrollIntoViewIfNeeded();
    await button("关闭").tap();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(attempts, Array(2).fill({ id: "home", revision: "0".repeat(32) }));
  });
}

test("检查中可关闭, 再检查其它热点按其公网权限展示", async t => {
  const { page, api, config, button, check, dialog } = await openHealth(t, 390);
  const gate = Promise.withResolvers<void>();
  await page.route(path, async route => {
    const { id } = route.request().postDataJSON();
    if (id === "home") {
      await gate.promise;
      return route.fulfill({ status: 401 });
    }
    return route.fulfill({ json: { checks: await api.checkWiFiHealth(config.networks[1]) } });
  });
  await Promise.all([page.waitForRequest(path), check.tap()]);
  await dialog.getByText(/正在检查/).waitFor();
  assert.ok(await button("重新检查").isDisabled());
  await button("关闭").tap();
  await dialog.waitFor({ state: "hidden" });
  await button("智能家居 健康检查").tap();
  gate.resolve();
  await dialog.getByText("此热点已按设置关闭公网访问.").waitFor();
  assert.equal(await dialog.getByText("已跳过", { exact: true }).count(), 2);
  await button("关闭").tap();
  await check.waitFor();
});

test("繁忙后可重试, 版本变化时重新加载列表, 登录过期时退出", async t => {
  const { page, config, button, check, dialog } = await openHealth(t, 390);
  const codes = [429, 409, 401];
  await page.route(path, route => route.fulfill({ status: codes.shift() }));
  await check.tap();
  await dialog.getByRole("alert").getByText(/请稍后重试/).waitFor();
  config.networks[0].ssid = "新名称";
  await button("重新检查").tap();
  await dialog.getByRole("alert").getByText(/配置已变化/).waitFor();
  assert.equal(await button("重新检查").count(), 0);
  await button("重新加载").tap();
  await button("新名称 健康检查").tap();
  await page.locator(".login-page").waitFor();
  assert.deepEqual(codes, []);
});
