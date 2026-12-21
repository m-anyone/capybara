import { Spinner } from "@heroui/react";
import { useState } from "react";
import type { Device } from "../api/devices";
import { Icon } from "../components/Icon";
import { DeviceFilters } from "./DeviceFilters";
import { DeviceRow, type DeviceAction } from "./DeviceRow";
import { allDevices, filterDevices } from "./filters";
import type { DeviceList, SessionExpired } from "./useDeviceList";

interface Props {
  list: DeviceList;
  rows?: Device[];
  offline?: boolean;
  onChange: SessionExpired;
  edit: (device: Device, field: DeviceAction) => void;
}

export function DeviceTable({ list, rows, offline, onChange, edit }: Props) {
  const [filters, setFilters] = useState(allDevices);
  const [expanded, setExpanded] = useState("");
  const result = rows && filterDevices(rows, filters);
  if (result && result.connection !== filters.connection) {
    setFilters({ ...filters, connection: result.connection });
  }
  return (
    <>
      {!rows && !list.error && <Spinner className="mx-auto my-10" />}
      {list.error && <p className="text-danger">{list.error}</p>}
      {result && <DeviceFilters value={filters} result={result} onChange={setFilters} />}
      {result && (result.visible.length ? (
        <div className="device-rows">
          <div className="device-columns device-line">
            <span>设备</span><span>连接方式</span><span>IP 地址</span><span>操作</span>
          </div>
          {result.visible.map(row => (
            <DeviceRow key={row.mac} device={row} routerTime={list.routerTime} timeZone={list.timeZone} expanded={expanded === row.mac}
              blocked={row.blocked ?? list.blocks.saved?.has(row.mac) ?? false} showBlocks={list.showBlocks}
              toggle={() => setExpanded(expanded === row.mac ? "" : row.mac)}
              edit={field => edit(row, field)} onChange={onChange} />
          ))}
        </div>
      ) : (
        <div className="device-empty">
          <Icon name="devices" />{rows?.length ? "没有匹配的设备" : offline ? "暂无离线设备" : "暂无在线设备"}
        </div>
      ))}
    </>
  );
}
