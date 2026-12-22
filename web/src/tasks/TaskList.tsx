import { Button, Card, Tooltip } from "@heroui/react";
import { interpreters, type Snapshot, type Summary } from "../api/tasks";
import { Icon } from "../components/Icon";
import { describe } from "./plans";
import { RunStatus } from "./RunStatus";
import { localTime, RouterTime } from "./Time";

interface Props {
  snapshot: Snapshot;
  busy: boolean;
  edit: (task: Summary) => void;
  run: (task: Summary) => void;
  remove: (task: Summary) => void;
}

export function TaskList({ snapshot, busy, edit, run, remove }: Props) {
  const { tasks, timezone, time } = snapshot;
  return (
    <Card>
      <Card.Header className="task-row">
        <Card.Title><Icon name="terminal" />任务列表</Card.Title>
        <RouterTime time={time} timezone={timezone} />
      </Card.Header>
      {!tasks.length ? (
        <div className="task-empty">
          <p className="font-medium text-foreground">暂无定时任务</p>
          <p>新建任务后可手动运行脚本, 再添加运行计划.</p>
        </div>
      ) : (
        <table className="task-table" aria-label="任务列表">
          <thead><tr><th>任务名称</th><th>运行计划</th><th>下次运行</th><th>最近结果</th><th>操作</th></tr></thead>
          <tbody>{tasks.map(task => {
            const active = task.plans.filter(p => p.enabled);
            const running = task.last?.status === "running";
            const missing = !snapshot.interpreters.includes(task.interpreter);
            const label = running ? "运行中" : "立即运行";
            return (
              <tr key={task.id}>
                <td data-label="任务名称">
                  <div>
                    <button className="task-name" disabled={busy} onClick={() => edit(task)}>{task.name}</button>
                    <p className={missing ? "text-xs text-danger" : "text-xs text-muted"}>
                      {missing && "缺少 "}{interpreters[task.interpreter]}
                    </p>
                  </div>
                </td>
                <td data-label="运行计划">
                  <div>{active.length ? active.map((p, i) => (
                    <p key={i} className={p.kind === "cron" ? "font-mono" : ""}>{describe(p)}</p>
                  )) : "仅手动"}</div>
                </td>
                <td data-label="下次运行">
                  {active.length && snapshot.cronIssue ? "待恢复" : task.next.length
                    ? localTime(task.next[0], timezone).replace(/:(\d\d)( UTC)?$/, "$2") : "-"}
                </td>
                <td data-label="最近结果"><RunStatus run={task.last} /></td>
                <td data-label="操作">
                  <div className="task-actions">
                    <Button size="sm" variant="secondary" aria-label={label + " " + task.name}
                      isDisabled={busy || running || missing} onPress={() => run(task)}><Icon name="play" />{label}</Button>
                    <Tooltip delay={400}>
                      <Button size="sm" isIconOnly variant="ghost" aria-label={"编辑 " + task.name}
                        isDisabled={busy} onPress={() => edit(task)}><Icon name="edit" /></Button>
                      <Tooltip.Content>编辑</Tooltip.Content>
                    </Tooltip>
                    <Tooltip delay={400}>
                      <Button size="sm" isIconOnly variant="ghost" aria-label={"删除 " + task.name} className="text-danger"
                        isDisabled={busy || running} onPress={() => remove(task)}><Icon name="trash" /></Button>
                      <Tooltip.Content>删除</Tooltip.Content>
                    </Tooltip>
                  </div>
                </td>
              </tr>
            );
          })}</tbody>
        </table>
      )}
    </Card>
  );
}
