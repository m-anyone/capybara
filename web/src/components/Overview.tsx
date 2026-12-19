import { useDeviceList } from "../devices/useDeviceList";
import { DevicesPage, DeviceActions } from "../devices/DevicesPage";
import type { Session } from "../api/session";
import { HostsPage } from "../hosts/HostsPage";
import { LogActions, LogsPage } from "../logs/LogsPage";
import { useLogs } from "../logs/useLogs";
import { SystemPage } from "../system/SystemPage";
import { SettingsPage } from "../settings/SettingsPage";
import { RebootNow } from "../reboot/RebootNow";
import { RebootPage } from "../reboot/RebootPage";
import { SpeedPage } from "../speed/SpeedPage";
import { StatusActions } from "../status/StatusActions";
import { StatusPage } from "../status/StatusPage";
import { useStatus } from "../status/useStatus";
import { WiFiPage } from "../wifi/WiFiPage";
import { pages, useNavigation } from "./navigation";
import { PageHeader } from "./PageHeader";
import { Sidebar } from "./Sidebar";

interface Props {
  session: Session;
  onChange: (session: Session | null) => void;
}

export default function Overview({ session, onChange }: Props) {
  const navigation = useNavigation();
  const showingStatus = navigation.page === "status";
  const status = useStatus(onChange, showingStatus);
  const logs = useLogs(navigation.page === "logs", onChange);
  const devices = useDeviceList(navigation.page === "devices", onChange);

  return (
    <div className="dashboard" onKeyDown={event => { if (event.key === "Escape") navigation.close(); }}>
      <Sidebar navigation={navigation} onSignOut={status.signOut} signingOut={status.signingOut} />
      <main className="workspace">
        <PageHeader title={pages[navigation.page].title} collapsed={navigation.collapsed} onToggle={navigation.toggle}>
          {showingStatus && <StatusActions status={status} />}
          {navigation.page === "devices" && <DeviceActions list={devices} />}
          {navigation.page === "logs" && <LogActions logs={logs} />}
          {navigation.page === "reboot-plan" && <RebootNow onChange={onChange} />}
        </PageHeader>
        <div className="page-width page-content">
          {status.error && <p role="alert" className="page-error">{status.error}</p>}
          {showingStatus && <StatusPage system={session.system} />}
          {navigation.page === "devices" && <DevicesPage list={devices} onChange={onChange} />}
          {navigation.page === "wifi" && <WiFiPage onChange={onChange} />}
          {navigation.page === "speed" && <SpeedPage hostname={session.system.hostname} onChange={onChange} />}
          {navigation.page === "logs" && <LogsPage logs={logs} onChange={onChange} />}
          {navigation.page === "system" && (
            <SystemPage hostname={session.system.hostname} onRename={status.rename} onChange={onChange} />
          )}
          {navigation.page === "settings" && <SettingsPage onChange={onChange} />}
          {navigation.page === "reboot-plan" && <RebootPage onChange={onChange} />}
          {navigation.page === "hosts" && <HostsPage onChange={onChange} />}
        </div>
      </main>
    </div>
  );
}
