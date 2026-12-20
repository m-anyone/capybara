import { Button, ButtonGroup, Card, InputGroup, Spinner, TextField } from "@heroui/react";
import { useState } from "react";
import type { Device } from "../api/devices";
import { Icon } from "../components/Icon";
import { DeviceBlocksDialog } from "./DeviceBlocksDialog";
import { DeviceHostnameDialog } from "./DeviceHostnameDialog";
import { DeviceIPDialog } from "./DeviceIPDialog";
import { DeviceNote } from "./DeviceNote";
import { DeviceRow } from "./DeviceRow";
import type { DeviceList, SessionExpired } from "./useDeviceList";

const time = new Intl.DateTimeFormat("zh-CN", { timeStyle: "medium", hourCycle: "h23" });
const filters = [["all", "全部"], ["wifi", "WiFi"], ["wired", "有线"]] as const;

export function DeviceActions({ list }: { list: DeviceList }) {
  return (
    <div className="status-actions">
      {list.updated && <time dateTime={list.updated.toISOString()}>{time.format(list.updated)} 更新</time>}
      <Button variant="secondary" className="device-block-list" aria-haspopup="dialog" onPress={() => list.showBlocks("list")}>
        <Icon name="block" />拉黑名单
      </Button>
      <Button variant="secondary" aria-label="刷新" isPending={list.busy} onPress={() => { list.refresh(); list.blocks.retry(); }}>
        <Icon name="refresh" /><span>刷新</span>
      </Button>
    </div>
  );
}

export function DevicesPage({ list, onChange }: { list: DeviceList; onChange: SessionExpired }) {
  const [filter, setFilter] = useState<string>("all");
  const [search, setSearch] = useState("");
  const [expanded, setExpanded] = useState("");
  const [editing, setEditing] = useState<{ device: Device; field: "hostname" | "ip" | "note" }>();
  const { rows, error } = list;

  const term = search.trim().toLowerCase();
  const visible = rows?.filter(row =>
    (filter === "all" || row.connection === filter) &&
    [row.hostname, row.mac, row.note, row.ssid, row.interface, row.fixedIp ?? "", ...row.addresses]
      .some(text => text.toLowerCase().includes(term)),
  );

  return (
    <Card className="device-list">
      {!rows && !error && <Spinner className="mx-auto my-10" />}
      {error && <p className="text-danger">{error}</p>}
      {rows && (
        <Card.Header>
          <ButtonGroup size="sm" aria-label="连接方式" className="device-filters">
            {filters.map(([key, name]) => (
              <Button key={key} variant={filter === key ? "primary" : "secondary"}
                aria-pressed={filter === key} onPress={() => setFilter(key)}>
                {name} <span>{key === "all" ? rows.length : rows.filter(d => d.connection === key).length}</span>
              </Button>
            ))}
          </ButtonGroup>
          <TextField aria-label="搜索设备" className="device-search" value={search} onChange={setSearch}>
            <InputGroup fullWidth>
              <InputGroup.Prefix><Icon name="search" /></InputGroup.Prefix>
              <InputGroup.Input type="search" placeholder="设备名, IP, MAC, 备注" autoComplete="off" />
            </InputGroup>
          </TextField>
        </Card.Header>
      )}
      {visible && (visible.length ? (
        <div className="device-rows">
          <div className="device-columns device-line">
            <span>设备</span><span>连接方式</span><span>IP 地址</span><span>备注</span><span>操作</span>
          </div>
          {visible.map(row => (
            <DeviceRow key={row.mac} device={row} expanded={expanded === row.mac}
              blocked={list.blocks.saved?.has(row.mac) ?? false} showBlocks={list.showBlocks}
              toggle={() => setExpanded(expanded === row.mac ? "" : row.mac)}
              edit={field => setEditing({ device: row, field })} onChange={onChange} />
          ))}
        </div>
      ) : (
        <div className="device-empty">
          <Icon name="devices" />{rows?.length ? "没有匹配的设备" : "暂无连接设备"}
        </div>
      ))}
      {editing?.field === "note" && <DeviceNote device={editing.device} onSave={list.saved} onChange={onChange}
        onClose={() => setEditing(undefined)} />}
      {editing?.field === "hostname" && <DeviceHostnameDialog device={editing.device} onRefresh={list.refresh} onChange={onChange}
        onClose={() => setEditing(undefined)} />}
      {editing?.field === "ip" && <DeviceIPDialog device={editing.device} onRefresh={list.refresh} onChange={onChange}
        onClose={() => setEditing(undefined)} />}
      {list.blockTarget && <DeviceBlocksDialog list={list} target={list.blockTarget} />}
    </Card>
  );
}
