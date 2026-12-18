import { Card } from "@heroui/react";
import type { Session } from "../api/session";
import { Icon } from "../components/Icon";
import { clockDuration } from "../format";
import { NetworkCard } from "./NetworkCard";
import { SystemCards } from "./SystemCards";

export function StatusPage({ system }: { system: Session["system"] }) {
  return (
    <div className="status-page">
      <Card className="device-banner" aria-label="路由器">
        <h2 className="device-name">{system.hostname}</h2>
        <p><Icon name="clock" />运行时间 <strong>{clockDuration(system.uptime)}</strong></p>
      </Card>
      <div className="status-grid">
        <SystemCards system={system} />
        <NetworkCard name="WAN" info={system.wan} />
        <NetworkCard name="LAN" info={system.lan} />
      </div>
    </div>
  );
}
