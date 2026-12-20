import { Button, Card, Chip, Spinner } from "@heroui/react";
import { useState } from "react";
import { loadHosts, saveHosts } from "../api/hosts";
import { Icon } from "../components/Icon";
import { useSetting } from "../hooks/useSetting";
import { HostEditor, type Edit } from "./HostEditor";

export function HostsPage({ onChange }: { onChange: (session: null) => void }) {
  const { saved, apply, error, retry } = useSetting(loadHosts, onChange);
  const [edit, setEdit] = useState<Edit>();

  if (error) return (
    <div className="flex flex-wrap items-center gap-3">
      <span className="text-danger">{error}</span>
      <Button variant="secondary" onPress={retry}>重新加载</Button>
    </div>
  );
  if (!saved) return <Spinner className="mx-auto my-10" />;
  const { hosts, revision } = saved;

  return (
    <Card className="host-list">
      <Card.Header>
        <Card.Title>域名映射 <Chip size="sm" variant="secondary">{hosts.length}</Chip></Card.Title>
        <Button onPress={() => setEdit({ kind: "add" })} isDisabled={hosts.length >= 256}>
          <Icon name="plus" />添加 host
        </Button>
        <Card.Description>使用路由器 DNS 的 WiFi 和有线设备共享这些记录.</Card.Description>
      </Card.Header>
      {hosts.length ? (
        <div>
          <div className="host-row host-columns"><span>域名</span><span>IP 地址</span><span>操作</span></div>
          {hosts.map(({ name, ip }) => (
            <div className="host-row" key={name + "/" + ip}>
              <strong>{name}</strong>
              <span>{ip}</span>
              <div className="host-actions">
                <Button variant="ghost" size="sm" onPress={() => setEdit({ kind: "edit", original: { name, ip } })}>编辑</Button>
                <Button variant="ghost" size="sm" className="text-danger"
                  onPress={() => setEdit({ kind: "delete", original: { name, ip } })}>删除</Button>
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div className="host-empty"><Icon name="hosts" />暂无域名映射</div>
      )}
      {hosts.length >= 256 && <p className="text-sm text-muted">已达到 256 条记录上限.</p>}
      {edit && <HostEditor edit={edit} hosts={hosts} onClose={() => setEdit(undefined)}
        onReload={async () => apply(await loadHosts())}
        onSave={async next => apply(await saveHosts({ hosts: next, revision }))} />}
    </Card>
  );
}
