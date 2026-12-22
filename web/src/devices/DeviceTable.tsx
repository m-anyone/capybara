import { Spinner } from "@heroui/react";
import { useState } from "react";
import type { Device } from "../api/devices";
import { Icon } from "../components/Icon";
import { DeviceFilters, TrafficSort } from "./DeviceFilters";
import { DeviceRow } from "./DeviceRow";
import { allDevices, filterDevices } from "./filters";
import type { DeviceList } from "./useDeviceList";

interface Props {
  list: DeviceList;
  rows?: Device[];
  offline?: boolean;
  onOpen: (mac: string) => void;
}

export function DeviceTable({ list, rows, offline, onOpen }: Props) {
  const [filters, setFilters] = useState(allDevices);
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
            <span>设备</span><span>连接方式</span>
            <span>{offline ? "上次 IP 地址" : "IP 地址"}</span>
            <span className="justify-self-end" title={filters.trafficDesc ? "恢复默认排序" : "近3天流量从高到低"}>
              <TrafficSort value={filters} onChange={setFilters} header />
            </span>
          </div>
          {result.visible.map(row => (
            <DeviceRow key={row.mac} device={row} list={list} onOpen={() => onOpen(row.mac)} />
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
