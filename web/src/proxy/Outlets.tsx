import { Button, Card, Chip } from "@heroui/react";
import type { ReactNode } from "react";
import { Icon } from "../components/Icon";
import { Editor, type DialogProps } from "./Editor";
import type { Outlet } from "./model";

interface HeaderProps {
  name: "订阅" | "分组";
  count: number;
  busy: boolean;
  add: () => void;
  children: ReactNode;
}

export function OutletHeader({ name, count, busy, add, children }: HeaderProps) {
  return (
    <Card className="proxy-card">
      <div className="proxy-line justify-between">
        <Card.Title><Icon name={name === "订阅" ? "download" : "lan"} />
          {name === "订阅" ? "代理订阅" : "本地分组"}<Chip variant="secondary" size="sm">{count}</Chip>
        </Card.Title>
        <Button onPress={add} isDisabled={busy || count >= (name === "订阅" ? 32 : 64)}><Icon name="plus" />添加{name}</Button>
      </div>
      <p className="text-muted">{children}</p>
    </Card>
  );
}

export function DeleteOutlet({ original, ...props }: DialogProps & { original: Outlet }) {
  const { groups, devices } = props.panel.state;
  const subscription = "nodes" in original;
  const affected = devices.filter(d => d.target === original.id);
  const refs = subscription ? groups.filter(group => group.members.some(m => m.subscription === original.id)) : [];
  return (
    <Editor {...props} action="删除" danger disabled={!!(affected.length || refs.length)} title={subscription ? "删除订阅" : "删除分组"}
      command={{ action: "delete", id: original.id, revision: original.revision }}>
      <p>确认删除 <strong>{original.name}</strong>?</p>
      {!!affected.length && <p>使用此出口的设备有 {affected.length} 台, 请先在设备管理中更换出口.{" "}
        {affected.map(d => d.mac.toUpperCase()).join(", ")}</p>}
      {!!refs.length && <p className="text-danger">请先在以下分组移除此订阅的节点.{" "}
        {refs.map(g => g.name).join(", ")}</p>}
    </Editor>
  );
}
