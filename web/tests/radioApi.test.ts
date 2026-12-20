import assert from "node:assert/strict";
import { test } from "node:test";
import { simulateWiFi } from "../dev/wifiSimulation.ts";
import { SessionError } from "../src/api/session.ts";
import {
  loadWiFi, setWiFiRadio, wifiAPI, wiFiRadioDfs, wiFiRadioError, type WiFiRadioInput,
} from "../src/api/wifi.ts";

const revision = "0123456789abcdef".repeat(2);
const settings = {
  revision, channel: "auto", htmode: "HE80", txpower: "", currentChannel: 36, currentPower: 0, currentWidth: 80,
  channels: [36, 40, 44, 48, 52, 56, 60, 64, 149, 153, 157, 161, 165], dfs: [52, 56, 60, 64],
  htmodes: ["HE20", "HE40", "HE80", "HE160", "VHT80"], powers: [0, 12, 23], ssids: ["主 WiFi", "访客"],
};
const radio = { id: "radio1", band: "5g", disabled: false, settings };
const input = { channel: "36", htmode: "VHT80", txpower: "0" };

test("读取无线网卡参数仅保留公开字段, 未上报的实时值保留为空", async t => {
  const partial = { ...settings, currentPower: undefined, htmode: "HT40+", channels: [], dfs: [], powers: [] };
  const mock = t.mock.method(globalThis, "fetch", async () => Response.json({
    radios: [{ ...radio, settings: { ...settings, before: "secret" } }], networks: [],
  }));
  assert.deepEqual((await loadWiFi())?.radios, [radio]);
  mock.mock.mockImplementation(() => Response.json({ radios: [{ ...radio, settings: partial }], networks: [] }));
  const next = (await loadWiFi())!.radios[0].settings!;
  assert.equal(next.htmode, "HT40+");
  assert.ok(!Object.hasOwn(next, "currentPower"));
  for (const invalid of [{ revision: revision.toUpperCase() }, { channels: ["36"] }, { dfs: [1] }, { htmodes: [false] },
    { powers: [61] }, { ssids: [null] }, { currentPower: -1 }, { currentWidth: 88 }, { currentChannel: 0 }]) {
    mock.mock.mockImplementation(() => Response.json({
      radios: [{ ...radio, settings: { ...settings, ...invalid } }], networks: [],
    }));
    await assert.rejects(loadWiFi(), { status: 0 });
  }
});

test("保存网卡只提交确认版本和三个 UCI 字段, 响应沿用 WiFi 列表", async t => {
  const signal = new AbortController().signal;
  const timeout = t.mock.method(AbortSignal, "timeout", () => signal);
  const updated = { radios: [{ ...radio, settings: { ...settings, ...input } }], networks: [] };
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/wifi-radio");
    assert.equal(init.method, "PUT");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.cache, "no-store");
    assert.equal(init.signal, signal);
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("Content-Type"), "application/json");
    assert.deepEqual(JSON.parse(String(init.body)), { id: radio.id, revision, ...input });
    return Response.json(updated);
  });
  const extras = { ...input, revision: "forged", password: "private", disabled: true };
  assert.deepEqual(await wifiAPI.setWiFiRadio(radio, extras), updated);
  assert.equal(timeout.mock.calls[0].arguments[0], 60_000);
});

test("网卡写入拦截越界值, 错误编号可定位到对应请求, 过期会话交回登录页", async t => {
  const mock = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  for (const patch of [{ channel: "1" }, { channel: "036" }, { htmode: "HT40" }, { txpower: "22" },
    { channel: 36 }, { htmode: null }, { txpower: null }, { txpower: "12 " }, { txpower: 0 }]) {
    await assert.rejects(setWiFiRadio(radio, { ...input, ...patch } as WiFiRadioInput), { status: 400 });
  }
  for (const bad of [{ id: "x.y" }, { settings: undefined }, { settings: { ...settings, revision: "old" } }]) {
    await assert.rejects(setWiFiRadio({ ...radio, ...bad }, input), { status: 400 });
  }
  assert.equal(mock.mock.callCount(), 0);
  assert.equal(await setWiFiRadio(radio, input), null);
  for (const status of [400, 409, 500, 503]) {
    mock.mock.mockImplementation(() => new Response(null, { status, headers: { "X-Request-ID": "abcdef0123456789" } }));
    await assert.rejects(setWiFiRadio(radio, input), error => error instanceof SessionError && error.status === status
      && /无线网卡.*abcdef0123456789/.test(error.message));
  }
});

test("无线模式和宽度按完整的子信道组合校验, DFS 提醒覆盖扩展信道", () => {
  const check = (channel: string, htmode: string) => wiFiRadioError(radio, { ...input, channel, htmode });
  assert.equal(check("64", "HE160"), "");
  assert.equal(check("149", "HE80"), "");
  assert.equal(check("165", "HE20"), "");
  assert.match(check("149", "HE160"), /信道/);
  assert.match(check("165", "HE40"), /信道/);
  assert.equal(wiFiRadioDfs(radio, input), false);
  assert.equal(wiFiRadioDfs(radio, { ...input, htmode: "HE160" }), true);
  const narrow = { ...radio, settings: { ...settings, channels: [36, 40, 48, 149, 165], dfs: [] } };
  assert.match(wiFiRadioError(narrow, { ...input, channel: "auto" }), /信道不足/);
  assert.match(wiFiRadioError(narrow, input), /信道/);
  const missing = { ...radio, settings: { ...settings, channels: [], dfs: [] } };
  assert.match(wiFiRadioError(missing, { ...input, channel: "auto" }), /没有可用信道/);
  const old = { ...radio, settings: { ...settings, htmode: "HT40+", channels: [], htmodes: [], dfs: [] } };
  assert.equal(wiFiRadioError(old, { channel: "auto", htmode: "HT40+", txpower: "12" }), "");
  const low = { ...radio, band: "2g", settings: { ...settings, channels: [1, 5, 6, 14], dfs: [], htmode: "HE20" } };
  assert.equal(wiFiRadioError(low, { ...input, channel: "5", htmode: "HE40" }), "");
  assert.ok(wiFiRadioError(low, { ...input, channel: "6", htmode: "HE40" }));
  assert.ok(wiFiRadioError(low, { ...input, channel: "14", htmode: "HE20" }));
  assert.ok(wiFiRadioError(low, { ...input, channel: "auto", htmode: "HE80" }));
});

test("模拟网卡变更同步实时值, 保护另一网卡和热点属性, 关联热点变化使旧确认过期", async () => {
  const api = simulateWiFi();
  const before = (await api.loadWiFi())!;
  const [low, high] = before.radios;
  assert.deepEqual(low.settings?.ssids, ["客厅", "智能家居"]);
  assert.deepEqual(high.settings?.ssids, ["客厅"]);
  const change = { ...input, channel: "149", htmode: "VHT40" };
  const first = (await api.setWiFiRadio(high, change))!;
  const actual = first.radios[1].settings!;
  assert.deepEqual(first.networks, before.networks);
  assert.deepEqual(first.radios[0], low);
  assert.notEqual(actual.revision, high.settings?.revision);
  assert.deepEqual([actual.currentChannel, actual.currentWidth, actual.currentPower], [149, 40, 0]);
  await assert.rejects(api.setWiFiRadio(high, input), { status: 409 });
  await assert.rejects(api.setWiFiRadio(first.radios[1], { ...input, channel: "1" }), { status: 400 });
  assert.deepEqual(await api.loadWiFi(), first);
  const moved = (await api.setWiFiBands(first.networks[1], ["radio1"]))!;
  assert.deepEqual(moved.radios.map(r => r.settings?.ssids), [["客厅"], ["客厅", "智能家居"]]);
  await assert.rejects(api.setWiFiRadio(first.radios[1], input), { status: 409 });
  const removed = (await api.deleteWiFi(moved.networks[0]))!;
  assert.deepEqual(removed.radios.map(r => r.settings?.ssids), [[], ["智能家居"]]);
  assert.equal(removed.radios[0].settings?.currentPower, undefined);
});
