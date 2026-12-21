import { Button, ButtonGroup, Chip, Spinner } from "@heroui/react";
import { useCallback, useState } from "react";
import type { Device } from "../api/devices";
import { formatBytes } from "../api/traffic";
import { loadSetup, setupError, startSetup, type TrafficSetupExpectation } from "../api/trafficSetup";
import { Icon } from "../components/Icon";
import { ServiceSetup } from "../components/ServiceSetup";
import { TrafficArchiveWarning } from "./TrafficArchiveWarning";
import { TrafficResetDialog } from "./TrafficResetDialog";
import { TrafficStorageWarning } from "./TrafficStorageWarning";
import { periods, trafficCaption } from "./trafficPeriods";
import type { SessionExpired } from "./useDeviceList";
import { useTraffic } from "./useTraffic";

// 把动作绑定到用户看到的服务状态, 每次重试都核对同一条件.
const actions: Record<number, { label: string; expected: TrafficSetupExpectation }> = {
  409: { label: "切换为按天统计", expected: "monthly" },
  412: { label: "修复配置", expected: "mismatch" },
  424: { label: "安装并启用", expected: "missing" },
  502: { label: "启动服务", expected: "stopped" },
};

export function DeviceTrafficPanel({ device, onChange }: { device: Device; onChange: SessionExpired }) {
  const [confirming, setConfirming] = useState(false);
  const { rate, data, failure, retry, refresh, reportFailure } = useTraffic(device.mac, onChange, confirming, device.online);
  const [setupChanged, setSetupChanged] = useState(false);
  const refreshSetup = useCallback((state: "success" | "changed") => {
    setSetupChanged(state === "changed");
    retry();
  }, [retry]);
  const [period, setPeriod] = useState(0);
  const reset = (
    <>
      <Button size="sm" variant="ghost" aria-label="重置流量统计" className="traffic-reset text-danger"
        onPress={() => setConfirming(true)}>重置统计</Button>
      {confirming && <TrafficResetDialog device={device} onChange={onChange} onClose={() => setConfirming(false)}
        onMismatch={error => { setConfirming(false); reportFailure(error); }}
        onRefresh={() => { setConfirming(false); retry(); }} />}
    </>
  );
  if (failure) {
    const action = actions[failure.status];
    const description = failure.status === 409 || failure.status === 424
      ? failure.text + ". 启用后按天归档, 历史记录保存在路由器上."
      : failure.text;
    return action ? (
      <ServiceSetup key={action.expected} action={action.label} start={() => startSetup(action.expected)} check={loadSetup}
        description={setupChanged ? "服务状态已变化, 请重新确认. " + description : description}
        explain={setupError} onReady={refreshSetup} onChange={onChange} />
    ) : (
      <div className="flex flex-wrap items-center gap-3">
        <span className="text-danger">{failure.text}</span>
        <Button size="sm" variant="secondary" onPress={retry}>重新加载</Button>
        {/* 重置请求已受理时, 通过重新读取统计确认计数是否已保存. */}
        {failure.status !== 507 && reset}
      </div>
    );
  }
  if (!data) return <Spinner size="sm" className="mx-auto my-4" />;
  const value = data.totals[period];
  const state = data.states[period];
  return (
    <div className="traffic">
      {device.online && (
        <div className="traffic-section">
          <h3>实时速率</h3>
          <dl className="traffic-values">
            <div><dt><Icon name="arrow" />下载</dt><dd>{rate ? formatBytes(rate.download) + "/s" : "采样中"}</dd></div>
            <div><dt><Icon name="arrow" />上传</dt><dd>{rate ? formatBytes(rate.upload) + "/s" : "采样中"}</dd></div>
          </dl>
        </div>
      )}
      <div className="traffic-section traffic-totals">
        <div className="traffic-heading">
          <h3>流量统计</h3>
          <ButtonGroup size="sm" aria-label="统计范围" className="traffic-range">
            {periods.map(({ name }, i) => (
              <Button key={name} variant={i === period ? "primary" : "secondary"}
                aria-pressed={i === period} onPress={() => setPeriod(i)}>{name}</Button>
            ))}
          </ButtonGroup>
        </div>
        <dl className="traffic-values">
          <div><dt>下载</dt><dd>{value ? formatBytes(value.download) : "—"}</dd></div>
          <div><dt>上传</dt><dd>{value ? formatBytes(value.upload) : "—"}</dd></div>
          <div><dt>合计</dt><dd>{value ? formatBytes(value.upload + value.download) : "—"}</dd></div>
        </dl>
        <div className="traffic-footer">
          <div className="traffic-caption">
            {state === "loading" && <><Spinner size="sm" />正在读取历史流量</>}
            {state === "incomplete" && <><Chip color="warning" size="sm" variant="soft">数据不完整</Chip>将自动重试</>}
            {state === "ready" && trafficCaption(data, period)}
          </div>
          {reset}
        </div>
      </div>
      {data.archiveIssue && <TrafficArchiveWarning issue={data.archiveIssue} refresh={refresh} onChange={onChange} />}
      {data.storage && <TrafficStorageWarning {...data.storage} />}
    </div>
  );
}
