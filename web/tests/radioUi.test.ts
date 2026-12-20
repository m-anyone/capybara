import { strict as assert } from "node:assert";
import { test } from "node:test";
import type { WiFiNetwork, WiFiRadioSettings } from "../src/api/wifi.ts";
import { affectedSSIDs, canEditRadio, channelLabel, powerLabel, radioOptions, splitMode } from "../src/wifi/radioOptions.ts";

const radio = { id: "radio1", band: "5g", disabled: false };
const settings: WiFiRadioSettings = {
  revision: "1".repeat(32), channel: "auto", htmode: "HE80", txpower: "",
  channels: [36, 40, 44, 48], dfs: [], powers: [0, 10, 20], ssids: ["来宾", "客厅"],
  htmodes: ["NOHT", "HT40", "HT20", "VHT20", "VHT80", "HE20", "HE40", "HE80"],
};

test("无线网卡确认范围合并系统热点和双频 WiFi 的两个接口, 排除其他网卡", () => {
  const network: WiFiNetwork = {
    revision: "a".repeat(32),
    id: "home", ssid: "客厅", radio: "radio1", encryption: "psk2", disabled: false,
    internet: true, canToggle: true, canChangeBands: true,
  };
  assert.deepEqual(affectedSSIDs({ ...radio, settings }, [
    network,
    { ...network, id: "test", ssid: " 书房 ", radio: "radio0", secondary: "radio1" },
    { ...network, id: "lab", ssid: "实验室", disabled: true },
    { ...network, id: "iot", ssid: "智能家居", radio: "radio0" },
  ]), ["来宾", "客厅", " 书房 ", "实验室"]);
});

test("切换无线模式按网卡能力生成宽度, 保留原宽度或回退至可用的较小宽度", () => {
  const options = radioOptions(settings, "HE80");
  assert.deepEqual(options.modes, ["NOHT", "HT", "VHT", "HE"]);
  assert.deepEqual(options.widths, ["HE20", "HE40", "HE80"]);
  assert.equal(options.changeMode("VHT"), "VHT80");
  assert.equal(options.changeMode("HT"), "HT40");
  assert.equal(options.changeMode("NOHT"), "NOHT");
  assert.deepEqual(radioOptions(settings, "HT40").widths, ["HT20", "HT40"]);
  assert.equal(splitMode("NOHT").widthLabel, "20 MHz");
  assert.equal(splitMode("HE80").label, "WiFi 6");
  assert.equal(splitMode("VHT").label, "WiFi 5");
  assert.equal(splitMode("HT").label, "WiFi 4");
});

test("自动信道和默认功率各出现一次, 0 dBm 单独展示, 缺少能力时保留 UCI 原值", () => {
  const options = radioOptions(settings, "HE80");
  assert.deepEqual(options.channels, ["auto", "36", "40", "44", "48"]);
  assert.deepEqual(options.powers, ["", "0", "10", "20"]);
  assert.equal(channelLabel("auto"), "自动");
  assert.equal(powerLabel("0"), "0 dBm");
  assert.equal(powerLabel(""), "系统默认");
  const partial = { ...settings, channel: "149", channels: [], txpower: "17", powers: [], htmode: "HT40+", htmodes: [] };
  const original = radioOptions(partial, partial.htmode);
  assert.deepEqual(original.channels, ["149"]);
  assert.deepEqual(original.powers, ["17"]);
  assert.deepEqual(original.widths, ["HT40+"]);
  assert.equal(canEditRadio(radio), false);
  assert.equal(canEditRadio({ ...radio, settings: partial }), false);
  assert.equal(canEditRadio({ ...radio, settings: { ...partial, htmodes: ["HE20"] } }), false);
  assert.equal(canEditRadio({ ...radio, settings: { ...partial, powers: [10] } }), true);
  assert.equal(canEditRadio({ ...radio, settings }), true);
  assert.equal(canEditRadio({ ...radio, settings, band: "6g" }), false);
});
