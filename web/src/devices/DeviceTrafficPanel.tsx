import { Button, ButtonGroup, Spinner } from "@heroui/react";
import { useState } from "react";
import { formatBytes } from "../api/traffic";
import { loadSetup, setupError, startSetup } from "../api/trafficSetup";
import { Icon } from "../components/Icon";
import { ServiceSetup } from "../components/ServiceSetup";
import type { SessionExpired } from "./useDeviceList";
import { useTraffic } from "./useTraffic";

const periods = ["当天", "三天", "七天", "三十天", "累计"];
const actions: Record<number, string> = { 424: "安装并启用", 502: "启动服务", 409: "切换为按天统计" };

export function DeviceTrafficPanel({ mac, onChange }: { mac: string; onChange: SessionExpired }) {
  const { rate, data, failure, retry } = useTraffic(mac, onChange);
  const [period, setPeriod] = useState(0);
  if (failure) {
    const action = actions[failure.status];
    const description = failure.status === 409 || failure.status === 424
      ? failure.text + ". 启用后按天归档, 历史记录保存在路由器上."
      : failure.text;
    return action ? (
      <ServiceSetup description={description} action={action} start={startSetup} check={loadSetup}
        explain={setupError} onReady={retry} onChange={onChange} />
    ) : (
      <div className="flex flex-wrap items-center gap-3">
        <span className="text-danger">{failure.text}</span>
        <Button size="sm" variant="secondary" onPress={retry}>重新加载</Button>
      </div>
    );
  }
  if (!data) return <Spinner size="sm" className="mx-auto my-4" />;
  const value = data.totals[period];
  const cycle = data.start.slice(11, 16);
  return (
    <div className="traffic">
      <div className="traffic-section">
        <h3>实时速率</h3>
        <dl className="traffic-values">
          <div><dt><Icon name="arrow" />下载</dt><dd>{rate ? formatBytes(rate.download) + "/s" : "采样中"}</dd></div>
          <div><dt><Icon name="arrow" />上传</dt><dd>{rate ? formatBytes(rate.upload) + "/s" : "采样中"}</dd></div>
        </dl>
      </div>
      <div className="traffic-section">
        <div className="traffic-heading">
          <h3>流量统计</h3>
          <ButtonGroup size="sm" aria-label="统计范围" className="traffic-range">
            {periods.map((name, i) => (
              <Button key={name} variant={i === period ? "primary" : "secondary"}
                aria-pressed={i === period} onPress={() => setPeriod(i)}>{name}</Button>
            ))}
          </ButtonGroup>
        </div>
        <dl className="traffic-values">
          <div><dt>下载</dt><dd>{formatBytes(value.download)}</dd></div>
          <div><dt>上传</dt><dd>{formatBytes(value.upload)}</dd></div>
          <div><dt>合计</dt><dd>{formatBytes(value.upload + value.download)}</dd></div>
        </dl>
        <p className="traffic-caption">{period === 4 ? "包含系统保留的全部记录" : "按路由器时间每天 " + cycle + " 起算"}</p>
      </div>
    </div>
  );
}
