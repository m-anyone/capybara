import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { simulateWiFi } from "../../dev/wifiSimulation.ts";
import { SessionError } from "../../src/api/session.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

// 用同一份模拟配置响应写入和关闭弹窗后的 GET, 同时记录浏览器真正发出的请求.
async function wifi(t: TestContext, width = 375, api = simulateWiFi()) {
  const page = await browser.newPage({
    viewport: { width, height: 740 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const writes: unknown[] = [];
  const failures: number[] = [];
  await page.route("**/api/session/wifi", async route => {
    const req = route.request();
    if (req.method() === "GET") return route.fulfill({ json: await api.loadWiFi() });
    const body = req.postDataJSON();
    writes.push({ method: req.method(), body });
    if (failures.length) return route.fulfill({ status: failures.shift() });
    if (req.method() === "DELETE") {
      // 从请求还原用户实际确认的频段, 让模拟器与另一端写入的最新配置比较.
      const { id, radio, ssid, expectedRadios } = body;
      if (!Array.isArray(expectedRadios) || !expectedRadios.includes(radio)) return route.fulfill({ status: 400 });
      const secondary = expectedRadios.find(value => value !== radio);
      try {
        return route.fulfill({ json: await api.deleteWiFi({ id, radio, ssid, secondary }) });
      } catch (error) {
        if (error instanceof SessionError) return route.fulfill({ status: error.status });
        throw error;
      }
    }
    const network = (await api.loadWiFi())!.networks.find(n => n.id === body.id)!;
    return route.fulfill({ json: await api.updateWiFi(network, body.update) });
  });
  await page.evaluate(() => { location.hash = "wifi"; });
  const rows = page.locator(".wifi-network");
  await rows.first().waitFor();
  const dialog = page.getByRole("dialog", { name: /^(编辑|删除) WiFi$/ });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const name = dialog.getByPlaceholder("最多 32 个 UTF-8 字节");
  return { page, rows, dialog, name, button, writes, failures };
}

const ref = { id: "home", radio: "radio0", ssid: "客厅" };

test("WiFi 仅显示信息和编辑入口, 编辑多项设置只需一次保存", async t => {
  const { rows, dialog, name, button, writes } = await wifi(t, 320);
  assert.equal(await rows.getByRole("switch").count(), 0);
  assert.equal(await rows.getByRole("button").count(), 2);
  assert.equal(await rows.first().locator(".wifi-permissions .check").count(), 3);
  assert.equal(await rows.last().locator(".wifi-permissions .close").count(), 3);
  assert.match(await rows.last().textContent() ?? "", /管理页已关闭/);
  await button("客厅 编辑 WiFi").tap();
  assert.equal(await button("保存").isDisabled(), true);
  await name.fill("新客厅");
  await dialog.getByText("5 GHz", { exact: true }).tap();
  await dialog.getByText("允许访问管理页").tap();
  await dialog.getByText("启用 WiFi", { exact: true }).tap();
  await dialog.getByText("管理页访问将受影响").waitFor();
  assert.deepEqual(writes, []);
  await button("保存").tap();
  await button("新客厅 编辑 WiFi").waitFor();
  assert.deepEqual(writes, [{ method: "PATCH", body: { ...ref, update: {
    newSSID: "新客厅", radios: ["radio0"], enabled: false,
    access: {
      internet: true, lan: true, admin: false,
      expectedAccess: { gateway: "192.168.240.1", internet: true, lan: true, admin: true },
    },
  } } }]);
  assert.equal(await rows.first().locator(".wifi-permissions .close").count(), 1);
  assert.equal(await rows.first().locator(".wifi-band").count(), 1);
  await rows.first().getByText("已停用").first().waitFor();
});

test("桌面编辑支持选择加密方式, 取消删除保留草稿, 确认删除使用原名称和频段", async t => {
  const { rows, page, dialog, name, button, writes } = await wifi(t, 1280);
  assert.equal(await rows.getByRole("button").count(), 2);
  await button("客厅 编辑 WiFi").tap();
  await dialog.locator(".select__trigger").tap();
  await page.getByRole("option", { name: "WPA3", exact: true }).tap();
  await button("保存").tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [{ method: "PATCH", body: { ...ref, update: { encryption: "sae" } } }]);
  await button("客厅 编辑 WiFi").tap();
  await name.fill("未保存");
  await dialog.getByText("5 GHz", { exact: true }).tap();
  await button("删除 WiFi").tap();
  await dialog.getByText("客厅", { exact: true }).waitFor();
  await dialog.getByText("2.4 GHz + 5 GHz", { exact: true }).waitFor();
  await dialog.getByText("取消", { exact: true }).tap();
  assert.equal(await name.inputValue(), "未保存");
  await button("删除 WiFi").tap();
  assert.equal(writes.length, 1);
  await button("确认删除").tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes.slice(1), [{ method: "DELETE", body: { ...ref, expectedRadios: ["radio0", "radio1"] } }]);
  assert.equal(await rows.count(), 1);
});

test("手机将 WiFi 改为双频后, 电脑上的单频删除请求被拒绝, 刷新后可重新确认", async t => {
  const api = simulateWiFi();
  const { rows, dialog, button, writes } = await wifi(t, 1280, api);
  const mobile = await wifi(t, 375, api);
  const original = { id: "iot", radio: "radio0", ssid: "智能家居" };
  await button("智能家居 编辑 WiFi").tap();
  await button("删除 WiFi").tap();
  await dialog.getByText("2.4 GHz", { exact: true }).waitFor();

  await mobile.button("智能家居 编辑 WiFi").tap();
  await mobile.dialog.getByText("5 GHz", { exact: true }).tap();
  await mobile.button("保存").tap();
  await mobile.dialog.waitFor({ state: "hidden" });
  await button("确认删除").tap();
  await dialog.getByRole("alert").getByText(/已取消删除.*重新确认名称和频段/).waitFor();
  assert.ok(await button("确认删除").isDisabled());
  assert.deepEqual(writes, [{ method: "DELETE", body: { ...original, expectedRadios: ["radio0"] } }]);

  await dialog.getByText("取消", { exact: true }).tap();
  await rows.filter({ hasText: "智能家居" }).getByText("5 GHz", { exact: true }).waitFor();
  await button("智能家居 编辑 WiFi").tap();
  await button("删除 WiFi").tap();
  await dialog.getByText("2.4 GHz + 5 GHz", { exact: true }).waitFor();
  await button("确认删除").tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes.slice(1), [{ method: "DELETE", body: { ...original, expectedRadios: ["radio0", "radio1"] } }]);
  assert.deepEqual((await api.loadWiFi())!.networks.map(n => n.ssid), ["客厅"]);
});

test("取消放弃编辑, 写入失败保留草稿供重试, 配置冲突要求重新打开", async t => {
  const { dialog, name, button, writes, failures } = await wifi(t);
  const edit = button("客厅 编辑 WiFi");
  await edit.tap();
  await name.fill("临时");
  await dialog.getByText("取消", { exact: true }).tap();
  assert.equal(writes.length, 0);
  await edit.tap();
  assert.equal(await name.inputValue(), "客厅");
  await name.fill("新名称");
  failures.push(503, 409);
  await button("保存").tap();
  await dialog.getByRole("alert").getByText(/请稍后重试/).waitFor();
  assert.equal(await name.inputValue(), "新名称");
  await button("保存").tap();
  await dialog.getByText(/请关闭弹窗/).waitFor();
  assert.ok(await button("保存").isDisabled());
  await dialog.getByText("取消", { exact: true }).tap();
  await edit.tap();
  assert.equal(await name.inputValue(), "客厅");
  assert.equal(writes.length, 2);
});
