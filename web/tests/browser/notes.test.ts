import { strict as assert } from "node:assert";
import { test } from "node:test";
import { chromium } from "playwright";
import { openRouter } from "./router.ts";

test("手机和电脑编辑同一备注, 保留草稿并按最新值再次确认", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const mac = "02:12:34:56:78:9a";
  const device = {
    mac, hostname: "TV", connection: "wired", interface: "lan1", addresses: [],
    ssid: "", signal: null, connectedSeconds: null,
  };
  let current = "客厅";
  const writes: unknown[] = [];

  async function open(width: number) {
    const page = await browser.newPage({
      viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
    });
    page.setDefaultTimeout(5000);
    await openRouter(page);
    await page.route("**/api/session/devices", route => {
      if (route.request().method() === "GET") return route.fulfill({ json: { devices: [{ ...device, note: current }] } });
      const body = route.request().postDataJSON();
      writes.push(body);
      if (body.expectedNote !== current) return route.fulfill({ status: 412, json: { mac, note: current } });
      current = body.note;
      return route.fulfill({ json: { mac, note: current } });
    });
    await page.evaluate(() => { location.hash = "devices"; });
    const dialog = page.getByRole("dialog");
    const field = dialog.getByPlaceholder("例如 客厅电视");
    const button = (name: string) => page.getByRole("button", { name, exact: true });
    const draft = async (value: string) => {
      await page.locator(".device-note").getByRole("button").tap();
      await field.fill(value);
    };
    await button("编辑备注").waitFor();
    return { dialog, field, button, draft };
  }

  const desktop = await open(1280);
  const phone = await open(320);
  const long = "x".repeat(64);
  await desktop.draft(long);
  await phone.draft("");
  await phone.button("保存").tap();
  await phone.dialog.waitFor({ state: "hidden" });
  await desktop.button("保存").tap();
  await desktop.dialog.getByRole("alert").getByText(/设备备注已变化/).waitFor();
  await desktop.dialog.getByText("已清空", { exact: true }).waitFor();
  assert.equal(await desktop.field.inputValue(), long);
  assert.equal(writes.length, 2);

  // 手机从空备注开始新增, 保存前电脑已再次确认, 手机需核对该长备注.
  await phone.draft("书房");
  await desktop.button("确认保存").tap();
  await desktop.dialog.waitFor({ state: "hidden" });
  await phone.button("保存").tap();
  await phone.dialog.getByText(long, { exact: true }).waitFor();
  assert.equal(await phone.field.inputValue(), "书房");
  assert.ok(await phone.dialog.evaluate(node => node.scrollWidth <= node.clientWidth + 1));
  assert.equal(current, long);
  await phone.button("确认保存").tap();
  await phone.dialog.waitFor({ state: "hidden" });
  assert.equal(current, "书房");
  assert.deepEqual(writes, [
    { mac, note: "", expectedNote: "客厅" },
    { mac, note: long, expectedNote: "客厅" },
    { mac, note: long, expectedNote: "" },
    { mac, note: "书房", expectedNote: "" },
    { mac, note: "书房", expectedNote: long },
  ]);
});
