import { Button, Card, Meter } from "@heroui/react";
import { Icon } from "../components/Icon";
import { useSpeedTest } from "./useSpeedTest";

const metrics = [
  { id: "latency", title: "往返延迟", icon: "clock", unit: "ms" },
  { id: "jitter", title: "延迟波动", icon: "activity", unit: "ms" },
  { id: "download", title: "下载带宽", icon: "download", unit: "Mbps" },
  { id: "upload", title: "上传带宽", icon: "upload", unit: "Mbps" },
] as const;

const phases = { latency: "正在测量延迟和波动", download: "正在测试下载", upload: "正在测试上传", done: "测速完成" };

export function SpeedPage({ hostname, onChange }: { hostname: string; onChange: (session: null) => void }) {
  const { state, sample, error, start, stop } = useSpeedTest(onChange);
  const running = state === "running";
  const percent = Math.round(sample.progress * 100);
  const status = running ? phases[sample.phase] + " · " + percent + "%"
    : state === "done" ? "测速完成" : state === "stopped" ? "测速已停止" : "测试期间会短暂占用局域网带宽";

  return (
    <Card className="speed-card">
      <Card.Header>
        <Card.Title><Icon name="devices" />当前设备</Card.Title>
        <Icon name="exchange" />
        <Card.Title><Icon name="router" /><span>{hostname}</span></Card.Title>
      </Card.Header>
      <dl className="speed-metrics">
        {metrics.map(({ id, title, icon, unit }) => {
          const value = sample[id];
          return (
            <div key={id} data-active={running && sample.phase === (id === "jitter" ? "latency" : id)}>
              <dt><Icon name={icon} />{title}</dt>
              <dd data-empty={value === null}>
                <strong>{value === null ? "—" : value.toFixed(value < 10 ? 2 : 1)}</strong>
                <span>{unit}</span>
              </dd>
            </div>
          );
        })}
      </dl>
      <Card.Footer>
        <div className="speed-progress">
          <p className={error ? "text-danger" : "text-muted"}>{error || status}</p>
          <Meter value={percent} maxValue={100} aria-label="测速进度">
            <Meter.Track><Meter.Fill /></Meter.Track>
          </Meter>
        </div>
        <Button variant={running ? "danger-soft" : "primary"} onPress={running ? stop : start}>
          <Icon name={running ? "stop" : "speed"} />
          {running ? "停止测速" : state === "idle" ? "开始测速" : "重新测速"}
        </Button>
      </Card.Footer>
    </Card>
  );
}
