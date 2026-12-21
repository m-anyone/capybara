import { Button, Card, Chip, Description, Input, Label, Switch, TextField } from "@heroui/react";
import { useState } from "react";
import type { Subscription } from "../api/proxy";
import { Icon } from "../components/Icon";
import { capacity } from "../format";
import { Editor, type DialogProps } from "./Editor";
import { date, nodeStatus } from "./model";
import { DeleteOutlet, OutletHeader } from "./Outlets";
import type { ProxyPanel } from "./useProxy";

type Dialog = { edit?: Subscription } | { remove: Subscription };

function SubscriptionEditor({ original, ...props }: DialogProps & { original?: Subscription }) {
  const [name, setName] = useState(original?.name ?? "");
  const [url, setUrl] = useState("");
  const [autoUpdate, setAuto] = useState(original?.autoUpdate ?? true);
  const { busy } = props.panel;
  const unchanged = name.trim() === original?.name && autoUpdate === original.autoUpdate && !url.trim();
  return (
    <Editor {...props} title={original ? "编辑订阅" : "添加订阅"}
      disabled={unchanged || !name.trim() || (!original && !url.trim())}
      command={{ action: "subscription", id: original?.id, name: name.trim(), revision: original?.revision ?? "",
        autoUpdate, url: url.trim() || undefined }}>
      <TextField fullWidth autoFocus value={name} onChange={setName} isReadOnly={busy}>
        <Label>订阅名称</Label><Input autoComplete="off" placeholder="例如, 日常" />
      </TextField>
      <TextField fullWidth value={url} onChange={setUrl} isReadOnly={busy}>
        <Label>订阅地址</Label>
        <Input type="url" autoComplete="off" autoCapitalize="none" spellCheck={false}
          placeholder={original ? "留空沿用原地址" : "https://"} />
        <Description>
          支持 HTTP Basic Auth, 建议使用 HTTPS.
          <span className="block">https://user:password@example.com/sub</span>
          用户名或密码中的 @ 请写成 %40.
        </Description>
      </TextField>
      <Switch isSelected={autoUpdate} onChange={setAuto} isDisabled={busy}>
        <Switch.Content>
          <Label>每 24 小时自动更新</Label>
          <Switch.Control><Switch.Thumb /></Switch.Control>
        </Switch.Content>
      </Switch>
      <p className="text-muted">从订阅导入节点, 分流策略使用卡皮巴拉的本地配置.</p>
    </Editor>
  );
}

function SubscriptionCard({ sub, panel, open }: { sub: Subscription; panel: ProxyPanel; open: (dialog: Dialog) => void }) {
  const [expanded, setExpanded] = useState(false);
  const { busy, state, save } = panel;
  const { id, revision, nodes, used, total } = sub;
  const available = state.service.running;
  return (
    <Card className="proxy-card">
      <div className="proxy-line justify-between">
        <h3 className="text-base font-semibold"><bdi>{sub.name}</bdi></h3>
        <div className="proxy-line">
          <Chip variant="secondary" size="sm">{sub.autoUpdate ? "每 24 小时更新" : "手动更新"}</Chip>
          <Button size="sm" variant="ghost" isDisabled={busy} onPress={() => open({ edit: sub })}>编辑</Button>
          <Button size="sm" variant="ghost" isDisabled={busy} className="text-danger" onPress={() => open({ remove: sub })}>删除</Button>
        </div>
      </div>
      <dl className="proxy-facts">
        <div><dt>上次更新</dt><dd>{date(sub.updatedAt)}</dd></div>
        {sub.autoUpdate && <div><dt>下次更新</dt><dd>{sub.nextAt ? date(sub.nextAt) : "待安排"}</dd></div>}
        {!!sub.expiresAt && <div><dt>到期时间</dt><dd>{date(sub.expiresAt)}</dd></div>}
        {!!total && <div><dt>剩余流量</dt><dd>{capacity(Math.max(0, total - (used ?? 0)))} / {capacity(total)}</dd></div>}
        {!total && !!used && <div><dt>已用流量</dt><dd>{capacity(used)}</dd></div>}
        {available && sub.current && <div><dt>当前节点</dt><dd><bdi>{sub.current}</bdi></dd></div>}
      </dl>
      {sub.error && <p className="text-danger">{sub.error}</p>}
      <div className="proxy-line justify-between border-t border-separator pt-3">
        <Button size="sm" variant="ghost" aria-expanded={expanded} isDisabled={!nodes.length} onPress={() => setExpanded(!expanded)}>
          <span className={expanded ? "rotate-90" : ""}><Icon name="chevron" /></span>{nodes.length} 个节点
        </Button>
        <div className="proxy-line">
          <Button size="sm" variant="secondary" isDisabled={busy || !available || !nodes.length}
            onPress={() => save({ action: "test", id, revision })}>测速</Button>
          <Button size="sm" variant="secondary" isDisabled={busy || !available}
            onPress={() => save({ action: "refresh", id, revision })}><Icon name="refresh" />立即更新</Button>
        </div>
      </div>
      {expanded && <ul className="proxy-nodes">{nodes.map(node => (
        <li className="proxy-node" key={node.name}>
          <bdi>{node.name}</bdi><span className="shrink-0 text-muted">{available ? nodeStatus(node) : "—"}</span>
        </li>
      ))}</ul>}
    </Card>
  );
}

export function Subscriptions({ panel }: { panel: ProxyPanel }) {
  const { state, busy } = panel;
  const [dialog, setDialog] = useState<Dialog>();
  function open(next: Dialog) { panel.clearError(); setDialog(next); }
  const close = () => setDialog(undefined);
  return (
    <>
      <OutletHeader name="订阅" count={state.subscriptions.length} busy={busy} add={() => open({})}>
        订阅可直接作为设备出口, 自动选择延迟较低的可用节点.{" "}
        {!state.service.running && <>保存后请到<a href="#proxy">代理概览</a>启动服务, 以更新和测试节点.</>}
      </OutletHeader>
      {state.subscriptions.map(sub => <SubscriptionCard key={sub.id} panel={panel} sub={sub} open={open} />)}
      {dialog && ("remove" in dialog
        ? <DeleteOutlet original={dialog.remove} panel={panel} close={close} />
        : <SubscriptionEditor original={dialog.edit} panel={panel} close={close} />)}
    </>
  );
}
