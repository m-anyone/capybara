import { Button, Card, Chip, Input, Label, ListBox, Select, TextField } from "@heroui/react";
import { useState } from "react";
import type { Group } from "../api/proxy";
import { Editor, type DialogProps } from "./Editor";
import { Members } from "./Members";
import { currentNode, inventory } from "./model";
import { DeleteOutlet, OutletHeader } from "./Outlets";
import type { ProxyPanel } from "./useProxy";

type Dialog = { edit?: Group } | { remove: Group };
const labels = { "url-test": "自动选择", fallback: "故障转移" };

function GroupEditor({ original, ...props }: DialogProps & { original?: Group }) {
  const [name, setName] = useState(original?.name ?? "");
  const [strategy, setStrategy] = useState<Group["strategy"]>(original?.strategy ?? "url-test");
  const [members, setMembers] = useState(original?.members ?? []);
  const { busy, state } = props.panel;
  const unchanged = name.trim() === original?.name && strategy === original.strategy
    && JSON.stringify(members) === JSON.stringify(original.members);
  return (
    <Editor {...props} title={original ? "编辑分组" : "添加分组"} wide disabled={unchanged || !name.trim()}
      command={{ action: "group", id: original?.id, revision: original?.revision ?? "", name: name.trim(), strategy, members }}>
      <TextField fullWidth autoFocus value={name} onChange={setName} isReadOnly={busy}>
        <Label>分组名称</Label><Input autoComplete="off" placeholder="例如, 香港" />
      </TextField>
      <Select fullWidth isDisabled={busy} value={strategy} onChange={value => {
        if (value === "url-test" || value === "fallback") setStrategy(value);
      }}>
        <Label>选择策略</Label>
        <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
        <Select.Popover><ListBox>
          {Object.entries(labels).map(([id, label]) => <ListBox.Item key={id} id={id} textValue={label}>{label}</ListBox.Item>)}
        </ListBox></Select.Popover>
      </Select>
      <p className="text-muted">{strategy === "fallback"
        ? "按顺序使用第一个可用节点. 优先节点恢复后, 新连接会自动切回."
        : "定期检测, 优先使用延迟较低的可用节点."}</p>
      <Members members={members} state={state} onChange={setMembers} ordered={strategy === "fallback"} busy={busy} />
    </Editor>
  );
}

export function Groups({ panel }: { panel: ProxyPanel }) {
  const { state, busy } = panel;
  const [dialog, setDialog] = useState<Dialog>();
  const catalog = inventory(state);
  function open(next: Dialog) { panel.clearError(); setDialog(next); }
  const close = () => setDialog(undefined);
  return (
    <>
      <OutletHeader name="分组" count={state.groups.length} busy={busy} add={() => open({})}>
        从多个<a href="#proxy-subscriptions">订阅</a>中选取节点. 分组为空时, 使用该分组的设备会自动直连.
      </OutletHeader>
      {state.groups.map(group => {
        const missing = group.members.filter(catalog.missing).length;
        const pending = group.members.filter(m => catalog.unknown.has(m.subscription)).length;
        const existing = group.members.length - missing;
        const current = currentNode(group, state.subscriptions);
        return (
          <Card key={group.id} className="proxy-card">
            <div className="proxy-line justify-between">
              <h3 className="text-base font-semibold"><bdi>{group.name}</bdi></h3>
              <div className="proxy-line">
                <Chip size="sm" variant="secondary">{labels[group.strategy]}</Chip>
                <Button size="sm" variant="ghost" isDisabled={busy} onPress={() => open({ edit: group })}>编辑</Button>
                <Button size="sm" variant="ghost" className="text-danger" isDisabled={busy} onPress={() => open({ remove: group })}>删除</Button>
              </div>
            </div>
            <dl className="proxy-facts">
              <div><dt>节点</dt><dd>{existing} 个{!!missing && " · " + missing + " 个已移除"}</dd></div>
              <div><dt>使用设备</dt><dd>{state.devices.filter(d => d.target === group.id).length} 台</dd></div>
              {!!existing && state.service.running && <div><dt>当前节点</dt><dd>{current || "待检测"}</dd></div>}
            </dl>
            {!existing && <p className="text-danger">分组为空, 当前使用直连.</p>}
            {!!pending && <p className="text-muted">{state.service.running
              ? pending + " 个节点暂时无法核对, 分组为空时会使用直连." : "代理服务未运行, 启动后可核对成员状态."}</p>}
          </Card>
        );
      })}
      {dialog && ("remove" in dialog
        ? <DeleteOutlet original={dialog.remove} panel={panel} close={close} />
        : <GroupEditor original={dialog.edit} panel={panel} close={close} />)}
    </>
  );
}
