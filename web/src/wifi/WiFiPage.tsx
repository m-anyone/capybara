import { Button, Card, Chip, Spinner } from "@heroui/react";
import { useState } from "react";
import { wifiAPI, type WiFiAPI } from "../api/wifi";
import { Icon } from "../components/Icon";
import { useSetting } from "../hooks/useSetting";
import { permissions } from "./access";
import { WiFiRow } from "./WiFiRow";
import type { WiFiAction } from "./actions";
import { WiFiDialog } from "./WiFiDialog";

interface Props {
  onChange: (session: null) => void;
  api?: WiFiAPI;
}

export function WiFiPage({ onChange, api = wifiAPI }: Props) {
  const [action, setAction] = useState<WiFiAction>();
  // 弹窗期间冻结列表, 让提交结果成为下一次轮询的起点.
  const { saved, apply, error, retry } = useSetting(api.loadWiFi, onChange, action ? null : 10_000);
  if (error) return (
    <div className="flex flex-wrap items-center gap-3">
      <span className="text-danger">{error}</span>
      <Button variant="secondary" onPress={retry}>重新加载</Button>
    </div>
  );
  if (!saved) return <Spinner className="mx-auto my-10" />;

  const { radios, networks } = saved;
  return (
    <Card className="wifi-list">
      <Card.Header>
        <Card.Title>无线网络 <Chip size="sm" variant="secondary">{networks.length}</Chip></Card.Title>
        <Button isDisabled={!radios.length} onPress={() => setAction({ kind: "add" })}>
          <Icon name="plus" />添加 WiFi
        </Button>
      </Card.Header>
      {networks.length ? (
        <div>
          <div className="wifi-row wifi-columns">
            <span>名称 / 网段</span><span>频段</span><span>连接设备</span><span>加密方式</span>
            <span>启用</span>{permissions.map(p => <span key={p.key}>{p.label}</span>)}<span>操作</span>
          </div>
          {networks.map(network => (
            <WiFiRow key={network.id} network={network} radios={radios} onAction={setAction} />
          ))}
        </div>
      ) : (
        <div className="wifi-empty">
          <Icon name="wifi" />{radios.length ? "暂无 WiFi 网络" : "未检测到无线设备"}
        </div>
      )}
      {action && <WiFiDialog api={api} action={action} config={saved} onClose={() => setAction(undefined)} onSave={apply} />}
    </Card>
  );
}
