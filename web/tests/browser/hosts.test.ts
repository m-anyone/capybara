import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { Host } from "../../src/api/hosts.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const nas = { name: "nas.lan", ip: "192.168.1.10" };
const printer = { name: "printer.lan", ip: "192.168.1.20" };

function hostRouter(t: TestContext, hosts: Host[]) {
  // 多个页面共享路由器上的同一份列表, 每个页面单独持有读取时的版本.
  const state = { hosts, revision: "a".repeat(32) };
  const writes: typeof state[] = [];
  async function open(width = 1280) {
    const page = await browser.newPage({
      viewport: { width, height: 640 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
    });
    t.after(() => page.close());
    page.setDefaultTimeout(5000);
    await openRouter(page);
    await page.route("**/api/session/hosts", route => {
      const req = route.request();
      if (req.method() === "PUT") {
        const body = req.postDataJSON();
        writes.push(body);
        if (body.revision !== state.revision) return route.fulfill({ status: 412 });
        state.hosts = body.hosts;
        state.revision = writes.length.toString(16).padStart(32, "0");
      }
      return route.fulfill({ json: state });
    });
    await page.evaluate(() => { location.hash = "hosts"; });
    const button = (name: string) => page.getByRole("button", { name, exact: true });
    await button("添加 host").waitFor();
    const dialog = page.getByRole("dialog");
    const name = dialog.getByPlaceholder("nas.lan");
    const ip = dialog.getByPlaceholder("IPv4 或 IPv6");
    async function add(host: Host) {
      await button("添加 host").tap();
      await name.fill(host.name);
      await ip.fill(host.ip);
      await button("保存并应用").tap();
    }
    return { page, dialog, button, name, ip, add };
  }
  return { open, state, writes };
}

test("电脑和手机先后添加 host, 手机重新加载后保留输入并由用户确认合并", async t => {
  const { open, state, writes } = hostRouter(t, []);
  const desktop = await open();
  const phone = await open(320);
  await desktop.add(nas);
  await desktop.dialog.waitFor({ state: "hidden" });
  const revision = state.revision;
  await phone.add(printer);
  const reload = phone.button("重新加载");
  await reload.waitFor();
  assert.equal(await phone.name.inputValue(), printer.name);
  assert.equal(await phone.ip.inputValue(), printer.ip);
  assert.ok(await phone.dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  assert.deepEqual(state.hosts, [nas]);
  await reload.tap();
  await reload.waitFor({ state: "hidden" });
  assert.equal(await phone.name.inputValue(), printer.name);
  assert.equal(await phone.ip.inputValue(), printer.ip);
  assert.equal(writes.length, 2);
  await phone.button("保存并应用").tap();
  await phone.dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [
    { revision: "a".repeat(32), hosts: [nas] },
    { revision: "a".repeat(32), hosts: [printer] },
    { revision, hosts: [nas, printer] },
  ]);
  assert.deepEqual(await phone.page.locator(".host-row strong").allTextContents(), [nas.name, printer.name]);
});

test("编辑期间同名 IPv4 和 IPv6 记录换序, 重载后仍修改原记录", async t => {
  const ipv6 = { ...nas, ip: "2001:db8::1" };
  const { open, state, writes } = hostRouter(t, [nas, ipv6]);
  const { button, ip, dialog } = await open();
  await button("编辑").first().click();
  await ip.fill(printer.ip);
  state.hosts = [ipv6, nas];
  state.revision = "b".repeat(32);
  await button("保存并应用").click();
  await button("重新加载").click();
  await button("保存并应用").click();
  await dialog.waitFor({ state: "hidden" });
  assert.equal(writes.length, 2);
  assert.deepEqual(state.hosts, [ipv6, { ...nas, ip: printer.ip }]);
});

test("重新加载失败时保留草稿, 重试后按最新列表检查同名记录", async t => {
  const { open, state, writes } = hostRouter(t, []);
  const { page, button, name, ip, add } = await open();
  state.hosts = [{ ...printer, ip: nas.ip }];
  state.revision = "b".repeat(32);
  await add(printer);
  const reload = button("重新加载");
  await reload.waitFor();
  await page.route("**/api/session/hosts", route => route.fulfill({ status: 503 }), { times: 1 });
  await reload.click();
  await page.getByText(/主机记录加载失败/).waitFor();
  assert.equal(await name.inputValue(), printer.name);
  assert.equal(await ip.inputValue(), printer.ip);
  assert.equal(await button("保存并应用").count(), 0);
  await reload.click();
  await page.getByText("该域名已有 IPv4 记录").waitFor();
  assert.ok(await button("保存并应用").isDisabled());
  assert.equal(writes.length, 1);
});

test("删除期间原记录已被移除, 重新加载后保护同一行的新记录", async t => {
  const { open, state, writes } = hostRouter(t, [nas]);
  const { page, button, dialog } = await open();
  await button("删除").click();
  state.hosts = [printer];
  state.revision = "b".repeat(32);
  await button("确认删除").click();
  await button("重新加载").click();
  await button("重新加载").waitFor({ state: "hidden" });
  const confirm = button("确认删除");
  assert.ok(!await confirm.isVisible() || await confirm.isDisabled());
  await dialog.getByRole("button", { name: /取消|关闭/ }).click();
  await dialog.waitFor({ state: "hidden" });
  assert.equal(writes.length, 1);
  assert.deepEqual(await page.locator(".host-row strong").allTextContents(), [printer.name]);
});
