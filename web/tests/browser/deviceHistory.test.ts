import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { Device } from "../../src/api/devices.ts";
import { deviceAction } from "./deviceActions.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const mac = "02:12:34:56:78:9a";
const revision = "c".repeat(32);
const routerTime = "2026-12-20T09:10:11+08:00";
const offline: Device = {
  mac, hostname: "tablet", connection: "wifi", band: "5g", ssid: "书房", interface: "phy0-ap0",
  online: false, addresses: [], lastAddresses: ["192.168.1.30", "fd00::3"],
  lastSeen: Date.parse(routerTime) / 1000 - 3 * 86400, signal: null, connectedSeconds: null, forgetRevision: revision,
};
const online: Device = {
  mac: "02:12:34:56:78:9b", hostname: "Desktop", connection: "wired", ssid: "", interface: "lan1",
  online: true, addresses: ["192.168.1.23"], signal: null, connectedSeconds: null,
};
const configured: Device = {
  mac: "02:12:34:56:78:9c", hostname: "printer", online: false, connection: "unknown", ssid: "", interface: "",
  addresses: [], fixedIp: "192.168.1.70", signal: null, connectedSeconds: null, forgetRevision: revision,
};

async function open(t: TestContext, width: number, devices: Device[], blocked = false, showOffline = true) {
  const page = await browser.newPage({
    viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN",
    timezoneId: "UTC", reducedMotion: "reduce",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(6000);
  await openRouter(page);
  await page.route("**/api/session/devices", route => route.fulfill({ json: { devices, routerTime, timeZone: "Asia/Shanghai" } }));
  await page.route("**/api/session/device-blocks", route => route.fulfill({
    json: { devices: blocked ? [{ mac, note: "禁止访问" }] : [] },
  }));
  await page.evaluate(() => { location.hash = "devices"; });
  await page.getByRole("heading", { name: "设备管理" }).waitFor();
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const trigger = button("离线设备 " + devices.filter(d => !d.online).length);
  await trigger.waitFor();
  const history = page.getByRole("dialog", { name: "离线设备" });
  if (showOffline) {
    await trigger.tap();
    await history.waitFor();
  }
  const rows = (showOffline ? history : page.locator("main")).locator(".device-summary");
  return { page, history, rows, button, trigger, dialog: page.getByRole("dialog", { name: "忘记设备" }) };
}

test("窄屏设备入口移至内容区, 主列表和离线弹窗筛选互相独立", async t => {
  const { page, history, rows, button, trigger } = await open(t, 1280, [online, offline], false, false);
  assert.deepEqual(await rows.locator(".device-identity").allTextContents(), ["Desktop"]);
  assert.equal(await page.getByRole("group", { name: "在线状态" }).count(), 0);
  for (const width of [320, 360, 390, 600, 601, 780, 781, 980, 981, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    const [a, b] = await Promise.all([trigger.boundingBox(), button("黑名单").boundingBox()]);
    assert.ok(a && b && a.x + a.width < b.x && a.y === b.y && a.height >= 40 && b.height >= 40);
    assert.equal(await trigger.evaluate(el => !!el.closest(".page-header")), width > 600);
    assert.ok(await page.evaluate(() => [document.documentElement, ...document.querySelectorAll(".header-inner, .device-list")]
      .every(el => el.scrollWidth <= el.clientWidth + 1)), String(width));
  }
  await button("有线 1").tap();
  await page.getByLabel("搜索设备").fill("Desktop");
  await trigger.tap();
  await history.getByText("tablet").waitFor();
  assert.equal(await history.getByRole("button", { name: /^有线 / }).count(), 0);
  await history.getByLabel("搜索设备").fill("书房");
  await button("关闭").tap();
  await history.waitFor({ state: "hidden" });
  assert.equal(await page.getByLabel("搜索设备").inputValue(), "Desktop");
  assert.equal(await button("有线 1").getAttribute("aria-pressed"), "true");
});

for (const width of [320, 1280]) {
  test(`${width}px 多条件筛选离线设备, 展示路由器时间和上次地址, 可设置固定 IP 和限速`, async t => {
    const { page, rows, button, history } = await open(t, width, [online, offline, configured]);
    assert.deepEqual(await rows.locator(".device-identity").allTextContents(), ["tablet", "printer"]);
    await rows.first().getByText("最后在线 3 天前").waitFor();
    await rows.first().getByText("上次 IP 192.168.1.30").waitFor();
    await rows.first().getByText("上次 书房").waitFor();
    await rows.last().getByText("暂无连接记录").waitFor();
    await rows.last().getByText("固定 IP 192.168.1.70").waitFor();
    await history.getByText(/超过 180 天.*永久保留/).waitFor();
    assert.ok(await page.evaluate(() =>
      [document.documentElement, ...document.querySelectorAll(".device-list, .device-summary, .device-filters")]
        .every(el => el.scrollWidth <= el.clientWidth + 1)));
    if (width < 980) {
      assert.ok(await page.locator(".device-filters button").evaluateAll(items =>
        items.every(item => item.clientHeight >= 40)));
    }
    await button("书房 1").tap();
    assert.equal(await rows.count(), 1);
    const search = history.getByLabel("搜索设备");
    await search.fill("192.168.1.23");
    await page.getByText("没有匹配的设备").waitFor();
    await search.fill("FD00::3");
    await button("tablet").tap();
    const details = page.locator(".device-details");
    await details.getByText("2026-12-17 09:10:11").waitFor();
    await details.getByText("流量统计", { exact: true }).waitFor();
    await button("修改限速").waitFor();
    assert.doesNotMatch(await details.innerText(), /实时速率|信号强度|连接时长/);
    assert.ok(await details.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    await page.route("**/api/session/device-ip?*", route => route.fulfill({ json: {
      mac, ip: "", revision, subnets: [{ cidr: "192.168.1.0/24", gateway: "192.168.1.1" }],
    } }));
    await history.getByRole("button", { name: "更多" }).tap();
    await page.getByRole("menuitem", { name: "设置固定 IP" }).tap();
    await page.getByText("上次 IPv4 192.168.1.30").waitFor();
    assert.equal(await page.getByRole("textbox", { name: "固定 IPv4 地址" }).inputValue(), "");
    assert.ok(await button("保存").isDisabled());
    await page.getByRole("dialog", { name: "设置固定 IP" }).getByText("取消", { exact: true }).tap();
    await history.waitFor();
    assert.equal(await search.inputValue(), "FD00::3");
    assert.equal(await rows.locator(".device-identity").getAttribute("aria-expanded"), "true");
    await button("修改限速").tap();
    await page.getByRole("dialog", { name: /修改限速/ }).waitFor();
    await page.getByRole("dialog", { name: "修改限速" }).getByText("取消", { exact: true }).tap();
    await history.waitFor();
  });
}

test("两端忘记同一台离线设备, 过期版本被拒绝, 用户核对最新状态后重新确认", async t => {
  const devices = [offline];
  const desktop = await open(t, 1280, devices);
  const phone = await open(t, 320, devices);
  const writes: unknown[] = [];
  for (const { page, dialog } of [desktop, phone]) {
    await page.route("**/api/session/device-forget", route => {
      const body = route.request().postDataJSON();
      writes.push(body);
      if (body.revision !== devices[0]?.forgetRevision) return route.fulfill({ status: 412 });
      devices.length = 0;
      return route.fulfill({ status: 204 });
    });
    await deviceAction(page, "忘记设备", "tap");
    await dialog.getByText(/设备名.*固定 IP.*限速.*流量统计/).waitFor();
  }
  assert.deepEqual(writes, []);
  await desktop.button("确认忘记").tap();
  await desktop.page.getByText("暂无离线设备").waitFor();
  // 另一端保留最初的确认快照, 同一 MAC 已重新接入并离线.
  const latest = "d".repeat(32);
  devices.push({ ...offline, hostname: "new-tablet", forgetRevision: latest });
  await phone.button("确认忘记").tap();
  await phone.dialog.getByRole("alert").getByText(/已变化/).waitFor();
  await phone.button("返回列表").tap();
  await phone.rows.getByText("new-tablet").waitFor();
  await deviceAction(phone.page, "忘记设备", "tap");
  await phone.dialog.getByText(/new-tablet/).waitFor();
  await phone.button("确认忘记").tap();
  await phone.page.getByText("暂无离线设备").waitFor();
  assert.deepEqual(writes, [{ mac, revision }, { mac, revision }, { mac, revision: latest }]);
});

test("拉黑设备永久保留, 菜单可查看名单及修改配置", async t => {
  const { page, rows, button } = await open(t, 320, [{
    ...offline, blocked: true, lastSeen: offline.lastSeen! - 180 * 86400, forgetRevision: undefined,
  }], true);
  await rows.getByText("已拉黑").waitFor();
  await rows.getByText("最后在线 183 天前").waitFor();
  await button("更多").tap();
  await page.getByRole("menu").waitFor();
  assert.deepEqual(await page.getByRole("menuitem").allTextContents(), ["设置设备别名", "修改设备名", "设置固定 IP", "查看黑名单"]);
  await page.getByRole("menuitem", { name: "查看黑名单" }).tap();
  await page.getByRole("dialog", { name: "黑名单" }).getByText(/拉黑期间永久保留/).waitFor();
  await page.getByText("禁止访问").waitFor();
});

test("仅有配置的设备支持手动忘记, 清理待恢复时引导前往设置页", async t => {
  const { page, button, dialog } = await open(t, 320, [configured]);
  await page.route("**/api/session/device-forget", route => route.fulfill({ status: 424 }));
  await deviceAction(page, "忘记设备", "tap");
  await dialog.getByText("固定 IP 192.168.1.70").waitFor();
  await button("确认忘记").tap();
  await dialog.getByRole("alert").getByText(/请到设置页/).waitFor();
  await button("返回列表").tap();
});

test("拉黑后立即同步行状态, 解禁后取得新版本再开放清理", async t => {
  const { page, rows, button } = await open(t, 390, [{ ...offline, blocked: false }]);
  const refreshed = Promise.withResolvers<void>();
  let blocked = false;
  await page.route("**/api/session/device-blocks", route => {
    if (route.request().method() === "PUT") blocked = route.request().postDataJSON().blocked;
    return route.fulfill({ json: { devices: blocked ? [{ mac, note: "" }] : [] } });
  });
  await page.route("**/api/session/devices", async route => {
    if (!blocked) await refreshed.promise;
    return route.fulfill({ json: { routerTime, devices: [{
      ...offline, blocked, hostname: blocked ? "tablet" : "unblocked", forgetRevision: blocked ? undefined : "b".repeat(32),
    }] } });
  });
  await deviceAction(page, "拉黑", "tap");
  await button("确认拉黑").tap();
  await rows.getByText("已拉黑").waitFor();
  await deviceAction(page, "查看黑名单", "tap");
  await button("取消拉黑").tap();
  await page.getByText("暂无拉黑设备").waitFor();
  await page.getByRole("dialog", { name: "黑名单" }).getByRole("button", { name: "关闭" }).tap();
  await rows.getByText("已拉黑").waitFor({ state: "hidden" });
  await button("更多").tap();
  await page.getByRole("menu").waitFor();
  assert.equal(await page.getByRole("menuitem", { name: "忘记设备" }).count(), 0);
  await page.keyboard.press("Escape");
  await page.getByRole("menu").waitFor({ state: "hidden" });
  refreshed.resolve();
  await rows.getByText("unblocked").waitFor();
  await deviceAction(page, "忘记设备", "tap");
  await button("确认忘记").waitFor();
});

for (const width of [320, 390, 1280]) {
  test(`${width}px 在线设备按 WiFi 分组, 合并同名双频并支持搜索, 兼容长名称`, async t => {
    const ssid = "W".repeat(32);
    const wifi: Device = { ...online, mac: "02:12:34:56:78:9d", connection: "wifi", ssid: offline.ssid, band: "2g", hostname: "Phone" };
    const devices: Device[] = [
      online, wifi, { ...wifi, mac: "02:12:34:56:78:9e", ssid, hostname: "TV" },
      { ...wifi, mac: "02:12:34:56:78:9f", ssid: "", hostname: "Watch" },
      { ...wifi, mac: "02:12:34:56:78:90", band: "5g", hostname: "Phone5" }, offline,
    ];
    const { page, rows, button } = await open(t, width, devices, false, false);
    const connections = page.getByRole("group", { name: "连接方式" });
    const options = connections.getByRole("button");
    const labels = await options.locator("bdi").allTextContents();
    assert.deepEqual(labels.slice(0, 2), ["全部", "有线"]);
    assert.deepEqual(labels.slice(2).sort(), [ssid, "书房", "未识别 WiFi"].sort());
    await button("未识别 WiFi 1").waitFor();
    const offsets = await options.evaluateAll(buttons => buttons.map(el => {
      const label = el.querySelector("bdi")!;
      const box = el.querySelector("svg")?.getBoundingClientRect();
      const center = label.getBoundingClientRect().top + parseFloat(getComputedStyle(label).lineHeight) / 2;
      return { offset: box ? box.top + box.height / 2 - center : 0, fits: el.scrollWidth <= el.clientWidth + 1, height: el.clientHeight };
    }));
    assert.ok(offsets.every(({ offset, fits, height }) => Math.abs(offset) <= 1 && fits && height >= 40), JSON.stringify(offsets));
    await button("书房 2").tap();
    assert.deepEqual(await rows.locator(".device-identity").allTextContents(), ["Phone", "Phone5"]);
    await page.getByLabel("搜索设备").fill("phone5");
    await rows.getByText("Phone5").waitFor();
    assert.equal(await rows.count(), 1);
    await page.getByLabel("搜索设备").fill("");
    await button(ssid + " 1").tap();
    await rows.getByText("TV").waitFor();
    assert.ok(await page.evaluate(() => [document.documentElement, ...document.querySelectorAll(".device-list, .device-summary, .device-networks")]
      .every(el => el.scrollWidth <= el.clientWidth + 1)));
    await connections.getByRole("button", { name: "全部 5" }).tap();
    assert.equal(await rows.count(), 5);
    await button("有线 1").tap();
    await rows.getByText("Desktop").waitFor();

    // 最后一台有线设备离开时切回全部, 重新接入后保持选择.
    devices.shift();
    await button("刷新").tap();
    await button("全部 4").waitFor();
    assert.equal(await connections.getByRole("button", { name: /^有线 / }).count(), 0);
    assert.equal(await button("全部 4").getAttribute("aria-pressed"), "true");
    assert.equal(await rows.count(), 4);
    devices.unshift(online);
    await button("刷新").tap();
    await button("有线 1").waitFor();
    assert.equal(await button("全部 5").getAttribute("aria-pressed"), "true");
    assert.equal(await rows.count(), 5);
  });
}
