import { Button, Card, Spinner } from "@heroui/react";
import { createPortal } from "react-dom";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { Confirm } from "./Confirm";
import { definition, edit } from "./draft";
import { Editor } from "./Editor";
import { History } from "./History";
import { TaskList } from "./TaskList";
import { useTasks } from "./useTasks";

interface Props {
  actions: HTMLDivElement | null;
  onChange: (session: null) => void;
}

export default function TasksPage({ actions, onChange }: Props) {
  const { snapshot, busy, error, refresh, draft, change, show, leave, command, ask, detail, submit } = useTasks(onChange);
  const id = draft?.base?.id ?? "";
  const sequence = snapshot?.tasks.filter(t => !id || id === t.id)
    .map(t => [t.id, t.last?.id, t.last?.status, t.next[0]].join()).join() ?? "";
  const active = snapshot?.tasks.find(t => t.plans.some(p => p.enabled));
  const stopped = snapshot?.cronIssue === "stopped";
  return (
    <div className="task-page">
      {error && (
        <div className="task-row">
          <p className="text-danger" role="alert">{error}</p>
          <Button size="sm" variant="secondary" onPress={refresh}>重新加载</Button>
        </div>
      )}
      {!snapshot && !error && <Spinner className="mx-auto my-10" />}
      {snapshot && (
        <>
          {actions && createPortal(draft ? (
            <Button variant="secondary" isDisabled={busy} onPress={leave}><Icon name="back" />任务列表</Button>
          ) : (
            <Button isDisabled={busy} onPress={() => show(edit(snapshot.timezone))}><Icon name="plus" />新建任务</Button>
          ), actions)}
          {active && snapshot.cronIssue && (
            <Card className="task-row">
              <p>{stopped ? "cron 服务已停止或开机自启已关闭." : "缺少 cron 服务或 crond, 请安装后重新检查."}</p>
              <ServiceSetupButton size="sm" busy={busy && command?.action === "repair"} isDisabled={busy}
                action={stopped ? "启动并启用 cron" : "重新检查"}
                onPress={stopped ? () => ask({ action: "repair", task: active }) : refresh} />
            </Card>
          )}
          {draft ? (
            <Editor draft={draft} snapshot={snapshot} busy={busy} change={change} cancel={leave}
              run={task => ask({ action: "run", task })} save={() => ask({ action: "save", task: definition(draft) })}
              onChange={onChange} />
          ) : (
            <TaskList snapshot={snapshot} busy={busy} edit={detail} run={task => detail(task, true)}
              remove={task => ask({ action: "delete", task })} />
          )}
          {(!draft || id) && <History key={id} id={id} sequence={sequence} timezone={snapshot.timezone} onChange={onChange} />}
        </>
      )}
      {command && <Confirm command={command} busy={busy} submit={submit} close={() => ask(undefined)} />}
    </div>
  );
}
