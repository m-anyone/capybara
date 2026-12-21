import { Button, Card, Spinner } from "@heroui/react";
import type { HostnameSnapshot } from "../api/hostname";
import type { Session } from "../api/session";
import { loadTimezones } from "../api/timezone";
import { Icon } from "../components/Icon";
import { useRouterClock } from "../hooks/useRouterClock";
import { useSetting } from "../hooks/useSetting";
import { FirmwareRow } from "./firmware/FirmwareRow";
import { HostnameEditor } from "./HostnameEditor";
import { TimezoneEditor } from "./TimezoneEditor";

interface Props {
  session: Session;
  onRename: (name: string, expected: HostnameSnapshot) => Promise<void>;
  onChange: (session: Session | null) => void;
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

export function SystemPage({ session, onRename, onChange }: Props) {
  const { saved, apply, error, retry } = useSetting(loadTimezones, onChange);

  return (
    <Card className="system-settings">
      <div className="system-row">
        <Card.Title><Icon name="router" />设备名</Card.Title>
        <p>{session.system.hostname}</p>
        <HostnameEditor session={session} onChange={onChange} onSave={onRename} />
      </div>
      {saved ? (
        <>
          <div className="system-row">
            <Card.Title><Icon name="globe" />系统时区</Card.Title>
            <p>{saved.current}</p>
            <TimezoneEditor saved={saved} apply={apply} />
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
      <FirmwareRow onChange={onChange} />
    </Card>
  );
}
