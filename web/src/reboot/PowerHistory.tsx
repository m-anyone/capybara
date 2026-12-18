import { Button, Card, Chip, Spinner } from "@heroui/react";
import { loadPowerHistory, runningSeconds, type PowerCycle } from "../api/power";
import { clockDuration } from "../format";
import { useRouterClock } from "../hooks/useRouterClock";
import { useSetting } from "../hooks/useSetting";

interface Props {
  routerTime: string;
  onChange: (session: null) => void;
}

function Timestamp({ value }: { value: string }) {
  // 直接展示设备当地时间, 避免按浏览器所在时区再次换算.
  return <time dateTime={value}>{value.slice(0, 10)} {value.slice(11, 19)}</time>;
}

function CycleRow({ cycle, now }: { cycle: PowerCycle; now: number }) {
  const seconds = runningSeconds(cycle, now);
  return (
    <tr>
      <td data-label="开机时间">
        <div className="power-start">
          <Timestamp value={cycle.started} />
          {cycle.current && <Chip size="sm" color="success" variant="secondary">本次开机</Chip>}
        </div>
      </td>
      <td data-label="关机时间">
        {cycle.stopped ? <Timestamp value={cycle.stopped} />
          : <span className="text-muted">{cycle.current ? "-" : "未记录"}</span>}
      </td>
      <td data-label="运行时长">{seconds === null ? "-" : clockDuration(seconds)}</td>
    </tr>
  );
}

export function PowerHistory({ routerTime, onChange }: Props) {
  const { saved, error, retry } = useSetting(loadPowerHistory, onChange);
  const { now } = useRouterClock(routerTime);
  return (
    <Card className="power-history">
      <Card.Header><Card.Title>最近开关机记录</Card.Title></Card.Header>
      {error ? (
        <div className="flex flex-wrap items-center gap-3">
          <span className="text-danger">{error}</span>
          <Button variant="secondary" onPress={retry}>重新加载</Button>
        </div>
      ) : !saved ? <Spinner className="mx-auto my-4" /> : saved.length === 0 ? (
        <p className="text-muted">暂无开关机记录</p>
      ) : (
        <table>
          <thead><tr><th>开机时间</th><th>关机时间</th><th>运行时长</th></tr></thead>
          <tbody>
            {saved.map((cycle, i) => <CycleRow key={i} cycle={cycle} now={now} />)}
          </tbody>
        </table>
      )}
    </Card>
  );
}
