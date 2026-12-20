import { Button, Card, Spinner } from "@heroui/react";
import { loadSettings } from "../api/settings";
import { Icon } from "../components/Icon";
import { useSetting } from "../hooks/useSetting";
import { ConfigTransfer } from "./ConfigTransfer";
import { PortEditor } from "./PortEditor";
import { UpdateRow } from "./UpdateRow";

export function SettingsPage({ onChange }: { onChange: (session: null) => void }) {
  const { saved, error, retry, clear } = useSetting(loadSettings, onChange);

  return (
    <div className="system-stack">
      <Card className="system-settings">
        <div className="system-row">
          <Card.Title><Icon name="wired" />运行端口</Card.Title>
          {saved ? (
            <>
              <p>{saved.port} {saved.fixed && <span className="text-muted">由启动参数 -listen 指定</span>}</p>
              {!saved.fixed && <PortEditor port={saved.port} onChange={onChange} onReload={() => { clear(); retry(); }} />}
            </>
          ) : error ? (
            <>
              <p role="alert" className="text-danger">{error}</p>
              <Button variant="secondary" size="sm" onPress={retry}>重新加载</Button>
            </>
          ) : <Spinner size="sm" />}
        </div>
        <UpdateRow onChange={onChange} />
      </Card>
      <ConfigTransfer onChange={onChange} />
    </div>
  );
}
