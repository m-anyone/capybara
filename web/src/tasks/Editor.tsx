import { Button, Card, Input, Label, TextField } from "@heroui/react";
import { interpreters, type Snapshot, type Task } from "../api/tasks";
import { Icon } from "../components/Icon";
import { Choice } from "./Choice";
import { Code } from "./Code";
import { Conflict, type ConflictProps } from "./Conflict";
import { changed, problem, type Fields } from "./draft";
import { PlanEditor } from "./PlanEditor";
import { usePreview } from "./usePreview";

interface Props extends Omit<ConflictProps, "latest" | "timezone"> {
  snapshot: Snapshot;
  save: () => void;
  run: (task: Task) => void;
  cancel: () => void;
  busy: boolean;
}

export function Editor({ draft, snapshot, onChange, change, save, run, cancel, busy }: Props) {
  const { fields, base } = draft;
  const latest = base ? snapshot.tasks.find(t => t.id === base.id) : undefined;
  const stale = snapshot.timezone !== draft.timezone || latest?.revision !== base?.revision;
  const dirty = changed(draft);
  const invalid = problem(fields, snapshot, base);
  const missing = !snapshot.interpreters.includes(fields.interpreter);
  const preview = usePreview(fields.plans, snapshot, onChange);
  const running = latest?.last?.status === "running";
  const options = Object.fromEntries(snapshot.interpreters.map(i => [i, interpreters[i]]));
  if (!options[fields.interpreter]) options[fields.interpreter] = interpreters[fields.interpreter] + " (缺失)";
  function patch(next: Partial<Fields>) {
    change({ ...draft, fields: { ...fields, ...next } });
  }

  return (
    <>
      {stale && (
        <Conflict key={snapshot.timezone + latest?.revision} draft={draft} latest={latest}
          timezone={snapshot.timezone} change={change} onChange={onChange} />
      )}
      <div className="task-editor">
        <Card className="task-script">
          <Card.Header className="task-row">
            <Card.Title><Icon name="terminal" />任务脚本</Card.Title>
            <span className="text-muted" role="status">{dirty ? "待保存" : base ? "已保存" : "新建任务"}</span>
          </Card.Header>
          <TextField fullWidth value={fields.name} onChange={name => patch({ name })}>
            <Label>任务名称</Label>
            <Input autoComplete="off" placeholder="例如 磁盘空间检查" />
          </TextField>
          <div className="grid gap-2">
            <label className="font-medium" htmlFor="task-code">脚本内容</label>
            <Code code={fields.code} interpreter={fields.interpreter} change={code => patch({ code })} />
          </div>
          <div className="task-params">
            <div className="grid gap-1">
              <span className="font-medium">解释器</span>
              <Choice label="解释器" value={fields.interpreter} options={options}
                change={value => patch({ interpreter: value as Fields["interpreter"] })} />
            </div>
            <TextField fullWidth value={fields.timeout} onChange={timeout => patch({ timeout })}>
              <Label>超时 (分钟)</Label>
              <Input type="number" min={1} max={1440} step={1} inputMode="numeric" />
            </TextField>
          </div>
          <p className="task-warning">脚本以 root 身份运行, 拥有路由器的完整系统权限. 请确认脚本内容可信.</p>
          {(base || dirty) && invalid && <p role="alert" className="text-danger">{invalid}</p>}
        </Card>
        <PlanEditor rules={fields.plans} patch={plans => patch({ plans })} snapshot={snapshot} preview={preview} />
        <div className="task-actions task-footer">
          {base && (
            <Button variant="secondary" className="mr-auto" onPress={() => run(base)}
              isDisabled={busy || stale || dirty || running || missing || !!invalid}>
              <Icon name="play" />{running ? "运行中" : "立即运行"}
            </Button>
          )}
          {(!base || dirty) && (
            <Button variant="ghost" isDisabled={busy || stale}
              onPress={() => base ? change({ ...draft, fields: draft.initial }) : cancel()}>{base ? "还原" : "取消"}</Button>
          )}
          <Button isDisabled={busy || stale || !dirty || !!invalid || !!preview.error || preview.loading} onPress={save}>保存任务</Button>
        </div>
      </div>
    </>
  );
}
