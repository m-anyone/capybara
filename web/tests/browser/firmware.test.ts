import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser, type Locator, type Route } from "playwright";
import { openRouter, session } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const idle = { current: session.system.version, revision: "a".repeat(32), needsSetup: false, state: "idle" };
const available = { ...idle, latest: "24.10.3", revision: "b".repeat(32), state: "available" };
const ready = { ...available, state: "ready", revision: "c".repeat(32), size: 16 * 1024 ** 2 };

async function openSystem(t: TestContext, width: number, respond: (route: Route) => Promise<void>) {
  const page = await browser.newPage({
    viewport: { width, height: 660 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(8000);
  await openRouter(page);
  await page.route("**/api/session/firmware", respond);
  await page.evaluate(() => { location.hash = "system"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  return { page, button, row: page.locator(".system-row").filter({ hasText: "OpenWrt 更新" }) };
}

async function checkLayout(row: Locator) {
  assert.ok(await row.evaluate(el => {
    const title = el.querySelector(".card__title")!;
    const box = title.getBoundingClientRect();
    const icon = title.querySelector("svg")!.getBoundingClientRect();
    const actions = [...el.querySelectorAll("button")];
    return el.scrollWidth <= el.clientWidth + 1 && box.height <= parseFloat(getComputedStyle(title).lineHeight) + 1
      && Math.abs(icon.y + icon.height / 2 - box.y - box.height / 2) <= 1
      && actions.every(btn => btn.clientWidth >= 40 && btn.clientHeight >= 40 && btn.scrollWidth <= btn.clientWidth + 1);
  }));
}

for (const width of [320, 1280]) {
  test(`${width}px 重连后容量${width === 320 ? "变小" : "缺失"}, 保留系统页和升级前的容量提示`, async t => {
    const resume = width === 1280;
    let booted = false;
    const writes: unknown[] = [];
    const { page, row, button } = await openSystem(t, width, route => {
      if (route.request().method() === "POST") {
        writes.push(route.request().postDataJSON());
        booted = true;
        return route.abort("connectionreset");
      }
      if (booted) return route.fulfill({ json: {
        ...idle, current: ready.latest, rootBytes: resume ? undefined : 104 * 1024 ** 2,
      } });
      booted = resume;
      return route.fulfill({ json: { ...ready, state: resume ? "installing" : "ready", rootBytes: 229307 * 4096 } });
    });
    let reloads = 0;
    page.on("load", () => reloads++);
    if (!resume) {
      await button("安装并重启").tap();
      await button("确认安装并重启").tap();
    }
    await row.getByText(/正在安装.*重启路由器/).waitFor();
    const alert = await row.getByRole("alert").innerText();
    assert.match(alert, /根文件系统容量恢复尚未确认.*升级前 895\.73 MiB/);
    assert.match(alert, resume ? /当前容量读取失败/ : /当前 104 MiB/);
    assert.match(await row.innerText(), /24\.10\.3/);
    await checkLayout(row);
    assert.equal(reloads, 0);
    assert.deepEqual(writes, resume ? [] : [{ action: "install", expected: ready.revision }]);
  });

  test(`${width}px 重连后根文件系统容量保持或增加, 自动刷新系统页`, async t => {
    const rootBytes = 229307 * 4096;
    let booted = false;
    const { page, row } = await openSystem(t, width, route => {
      assert.equal(route.request().method(), "GET");
      const json = booted ? { ...idle, current: ready.latest, rootBytes: rootBytes + (width === 320 ? 0 : 4096) }
        : { ...ready, state: "installing", rootBytes };
      booted = true;
      return route.fulfill({ json });
    });
    await row.getByText(/正在安装.*重启路由器/).waitFor();
    await page.waitForEvent("load");
    await row.getByText(ready.latest, { exact: true }).waitFor();
    assert.equal(await row.getByRole("alert").count(), 0);
  });

  test(`${width}px 提示准备 ext4 扩容工具, 下载完成和安装确认显示相同的原容量`, async t => {
    const rootBytes = 229307 * 4096;
    const { page, row, button } = await openSystem(t, width, route => {
      if (route.request().method() === "GET") return route.fulfill({ json: { ...available, rootBytes } });
      assert.deepEqual(route.request().postDataJSON(), { action: "download", expected: available.revision });
      return route.fulfill({ status: 202, json: { ...ready, rootBytes } });
    });
    await row.getByText(/下载固件时会同时准备 ext4 扩容工具/).waitFor();
    await checkLayout(row);
    await button("下载更新").tap();
    await row.getByText(/已下载并校验.*16 MiB/).waitFor();
    const hint = /保留根文件系统原有容量\s*895\.73 MiB\s*\(含文件系统开销\)/;
    assert.match(await row.innerText(), hint);
    assert.doesNotMatch(await row.innerText(), /扩容工具/);
    await checkLayout(row);
    await button("安装并重启").tap();
    const dialog = page.getByRole("dialog", { name: "安装 OpenWrt 更新" });
    assert.match(await dialog.innerText(), hint);
    assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1 &&
      [...el.querySelectorAll("button")].every(btn => btn.clientHeight >= 40 && btn.scrollWidth <= btn.clientWidth + 1)));
    await dialog.getByText("取消", { exact: true }).tap();
  });

  test(`${width}px 返回系统页查看构建队列, 排到队首后显示下载字节数`, async t => {
    const progress = [{ queueAhead: 17 }, { queueAhead: 0 }, { size: 1024 }];
    const { row } = await openSystem(t, width, route => {
      assert.equal(route.request().method(), "GET");
      return route.fulfill({ json: { ...available, state: "downloading", ...progress.shift() } });
    });
    for (const hint of [/等待构建 24\.10\.3.*前面还有 17 个任务/, /已排到队首/, /已下载 1 KiB/]) {
      await row.getByText(hint).waitFor();
      await checkLayout(row);
      assert.equal(await row.getByRole("button").count(), 0);
    }
  });

  test(`${width}px 检查 OpenWrt, 按需安装工具, 下载和确认重启, 断网后回读新版`, async t => {
    const missing = { ...available, needsSetup: true, revision: "d".repeat(32) };
    const writes: unknown[] = [];
    let status = idle;
    const { page, button, row } = await openSystem(t, width, route => {
      if (route.request().method() === "GET") return route.fulfill({ json: status });
      const body = route.request().postDataJSON();
      writes.push(body);
      if (body.action === "check") {
        status = width === 320 ? missing : available;
        return route.fulfill({ status: 202, json: { ...idle, state: "checking" } });
      }
      if (body.action === "setup") {
        status = available;
        return route.fulfill({ status: 202, json: { ...missing, state: "installingTool" } });
      }
      if (body.action === "download") {
        status = ready;
        return route.fulfill({ status: 202, json: { ...available, state: "downloading", size: 1024 } });
      }
      status = { ...idle, current: ready.latest };
      return route.abort("connectionreset");
    });
    await button("检查更新").waitFor();
    await checkLayout(row);
    assert.deepEqual(writes, []);
    await button("检查更新").tap();
    await row.getByText(/正在检查/).waitFor();
    if (width === 320) {
      await row.getByText(/需要安装.*owut/).waitFor();
      await checkLayout(row);
      await button("安装并启用").tap();
      await row.getByText(/正在安装 owut/).waitFor();
    }
    await row.getByText(/设备型号和软件包清单/).waitFor();
    assert.doesNotMatch(await row.innerText(), /扩容工具/);
    await checkLayout(row);
    await button("下载更新").tap();
    await row.getByText(/已下载 1 KiB/).waitFor();
    await row.getByText(/已下载并校验.*16 MiB/).waitFor();
    assert.doesNotMatch(await row.innerText(), /根文件系统/);
    await checkLayout(row);
    await button("安装并重启").tap();
    const dialog = page.getByRole("dialog", { name: "安装 OpenWrt 更新" });
    await dialog.waitFor();
    assert.match(await dialog.innerText(), /24\.10\.2.*24\.10\.3.*备份.*供电/s);
    assert.doesNotMatch(await dialog.innerText(), /根文件系统/);
    assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    await dialog.getByText("取消", { exact: true }).tap();
    await dialog.waitFor({ state: "hidden" });
    const expected = [
      { action: "check", expected: idle.revision },
      ...(width === 320 ? [{ action: "setup", expected: missing.revision }] : []),
      { action: "download", expected: available.revision },
    ];
    assert.deepEqual(writes, expected);
    await button("安装并重启").tap();
    await button("确认安装并重启").tap();
    await row.getByText(/正在安装.*重启路由器/).waitFor();
    await row.getByText(ready.latest, { exact: true }).waitFor();
    await button("检查更新").waitFor();
    assert.deepEqual(writes, [...expected, { action: "install", expected: ready.revision }]);
  });
}

test("旧固件确认失效后回读新状态, 用户再次确认, 校验失败后重新检查", async t => {
  const newer = { ...ready, latest: "24.10.4", revision: "f".repeat(32) };
  let status = ready;
  const writes: unknown[] = [];
  const { button, row } = await openSystem(t, 320, route => {
    if (route.request().method() === "GET") return route.fulfill({ json: status });
    const body = route.request().postDataJSON();
    writes.push(body);
    if (body.expected !== status.revision) return route.fulfill({ status: 412 });
    return route.fulfill({ status: 202, json: body.action === "install"
      ? { ...status, state: "failed", reason: "固件校验失败" } : { ...idle, state: "current" } });
  });
  await button("安装并重启").tap();
  status = newer;
  await button("确认安装并重启").tap();
  await row.getByText(/固件更新状态已变化/).waitFor();
  await row.getByText(/已下载并校验 24\.10\.4/).waitFor();
  assert.deepEqual(writes, [{ action: "install", expected: ready.revision }]);
  await button("安装并重启").tap();
  await button("确认安装并重启").tap();
  await row.getByText("固件校验失败").waitFor();
  await button("重新检查").tap();
  await row.getByText(/已是当前分支的最新版本/).waitFor();
  assert.deepEqual(writes.slice(1), [
    { action: "install", expected: newer.revision }, { action: "check", expected: newer.revision },
  ]);
});

test("缺少固件升级能力时显示原因, 系统时区仍可编辑", async t => {
  const { button, row, page } = await openSystem(t, 320, route => route.fulfill({
    json: { ...idle, state: "unsupported", reason: "当前系统缺少 sysupgrade" },
  }));
  await row.getByText(/缺少 sysupgrade/).waitFor();
  assert.equal(await row.getByRole("button").count(), 0);
  await button("编辑系统时区").tap();
  await page.getByRole("dialog").getByText("取消", { exact: true }).tap();
});

test("进入系统页接续工具安装, 失败后重新检查并手动重试", async t => {
  const missing = { ...available, needsSetup: true };
  const writes: string[] = [];
  let reads = 0;
  const { row, button } = await openSystem(t, 320, route => {
    if (route.request().method() === "GET") return route.fulfill({ json: ++reads === 1
      ? { ...missing, state: "installingTool" }
      : { ...missing, state: "failed", reason: "安装 owut 失败" } });
    const { action } = route.request().postDataJSON();
    writes.push(action);
    return route.fulfill({ status: 202, json: action === "check" ? missing : available });
  });
  await row.getByText(/正在安装 owut/).waitFor();
  await row.getByText("安装 owut 失败").waitFor();
  assert.deepEqual(writes, []);
  await button("重新检查").tap();
  await button("安装并启用").tap();
  await button("下载更新").waitFor();
  assert.deepEqual(writes, ["check", "setup"]);
});
