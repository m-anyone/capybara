import { Button, Card, Spinner } from "@heroui/react";
import { loadTimezones, setTimezone } from "../api/timezone";
import { Icon } from "../components/Icon";
import { useRouterClock } from "../hooks/useRouterClock";
import { useSetting } from "../hooks/useSetting";
import { ConfigTransfer } from "./ConfigTransfer";
import { SettingEditor } from "./SettingEditor";

interface Props {
  hostname: string;
  onRename: (name: string) => Promise<void>;
  onChange: (session: null) => void;
}

function LocalTime({ time }: { time: string }) {
  const { clock, offset } = useRouterClock(time);
  return (
    <div className="system-row">
      <Card.Title><Icon name="clock" />路由器时间</Card.Title>
      <p>{clock.toISOString().slice(0, 19).replace("T", " ")} <span className="text-muted">{offset}</span></p>
    </div>
  );
}

export function SystemPage({ hostname, onRename, onChange }: Props) {
  const { saved, apply, error, retry } = useSetting(loadTimezones, onChange);

  return (
    <div className="system-stack">
      <Card className="system-settings">
        <div className="system-row">
          <Card.Title><Icon name="router" />设备名</Card.Title>
          <p>{hostname}</p>
          <SettingEditor field="hostname" value={hostname} onSave={onRename} />
        </div>
        {saved ? (
          <>
            <div className="system-row">
              <Card.Title><Icon name="globe" />系统时区</Card.Title>
              <p>{saved.current}</p>
              <SettingEditor field="timezone" value={saved.current} zones={saved.zones}
                onSave={async zone => apply(await setTimezone(zone))} />
            </div>
            <LocalTime time={saved.routerTime} />
          </>
        ) : error ? (
          <div className="system-row">
            <Card.Title><Icon name="globe" />系统时区</Card.Title>
            <p className="text-danger">{error}</p>
            <Button variant="secondary" size="sm" onPress={retry}>重新加载</Button>
          </div>
        ) : <Spinner className="mx-auto my-6" />}
      </Card>
      <ConfigTransfer native onChange={onChange} />
    </div>
  );
}
