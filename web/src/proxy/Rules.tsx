import { Button, Card, Label, TextArea, TextField } from "@heroui/react";
import { useState } from "react";
import type { ProxyRules } from "../api/proxy";
import { Icon } from "../components/Icon";
import { SyncPanel } from "../webdav/SyncPanel";
import { Editor, type DialogProps } from "./Editor";
import { RuleUpdate } from "./RuleUpdate";
import { date, lines } from "./model";
import type { ProxyPanel } from "./useProxy";

const kinds = ["direct", "proxy"] as const;
const labels = { direct: "指定直连", proxy: "指定代理" };

function RuleEditor({ original, ...props }: DialogProps & { original: ProxyRules }) {
  const [draft, setDraft] = useState({ direct: original.direct.join("\n"), proxy: original.proxy.join("\n") });
  const direct = lines(draft.direct);
  const proxy = lines(draft.proxy);
  const overlap = direct.some(value => proxy.includes(value));
  const tooMany = direct.length + proxy.length > 512;
  const unchanged = kinds.every(k => lines(draft[k]).join("\n") === original[k].join("\n"));
  return (
    <Editor {...props} title="编辑自定义规则" disabled={overlap || tooMany || unchanged}
      command={{ action: "rules", revision: original.revision, direct, proxy }}>
      <p className="text-muted">每行填写一个域名, IP 或 CIDR 网段. 域名包含其子域名.</p>
      {kinds.map(k => (
        <TextField key={k} fullWidth value={draft[k]} onChange={value => setDraft({ ...draft, [k]: value })} isReadOnly={props.panel.busy}>
          <Label>{labels[k]}</Label>
          <TextArea rows={4} spellCheck={false} autoCapitalize="none" placeholder={"example.org\n203.0.113.0/24"} />
        </TextField>
      ))}
      {overlap && <p className="text-danger">同一个地址只能指定一种出口.</p>}
      {tooMany && <p className="text-danger">直连和代理规则合计最多 512 条.</p>}
    </Editor>
  );
}

export function Rules({ panel }: { panel: ProxyPanel }) {
  const { state: { rules, service }, busy, save } = panel;
  const [editing, setEditing] = useState<ProxyRules>();
  return (
    <>
      <Card className="proxy-card">
        <div className="proxy-line justify-between">
          <Card.Title><Icon name="globe" />智能分流</Card.Title>
          <Button size="sm" variant="secondary" isDisabled={busy || !service.running}
            onPress={() => save({ action: "refresh-rules", revision: rules.updateRevision })}><Icon name="refresh" />更新规则库</Button>
        </div>
        <p>中国大陆域名和 IP 使用直连, 其余公网请求使用设备指定的代理出口.</p>
        <p className="text-muted">上次更新 {date(rules.updatedAt)} · {service.running ? "每天自动更新" : "启动代理服务后更新"}</p>
        {rules.error && <p className="text-danger">{rules.error}</p>}
        <RuleUpdate panel={panel} />
      </Card>
      <Card className="proxy-card">
        <div className="proxy-line justify-between">
          <Card.Title><Icon name="settings" />自定义规则</Card.Title>
          <Button size="sm" isDisabled={busy} onPress={() => { panel.clearError(); setEditing(rules); }}>编辑规则</Button>
        </div>
        <p className="text-muted">所有使用智能分流的设备共用这些规则. 自定义规则优先于内置规则.</p>
        <SyncPanel resource="rules" revision={rules.revision} busy={busy} reload={panel.reload} onChange={panel.onChange} />
        <div className="grid gap-4 sm:grid-cols-2">
          {kinds.map(k => (
            <div key={k} className="grid content-start gap-2 border-t border-separator pt-3">
              <h3 className="font-semibold">{labels[k]} · {rules[k].length}</h3>
              {rules[k].length ? rules[k].map(value => <bdi key={value}>{value}</bdi>) : <p className="text-muted">暂无规则</p>}
            </div>
          ))}
        </div>
      </Card>
      {editing && <RuleEditor panel={panel} original={editing} close={() => setEditing(undefined)} />}
    </>
  );
}
