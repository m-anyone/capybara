import { Button, Chip } from "@heroui/react";
import { useEffect, useState } from "react";
import { modules, type LogEntry } from "../api/logs";
import { Icon } from "../components/Icon";
import { logLines } from "./entries";

const colors = { ERROR: "danger", WARN: "warning", INFO: "success", DEBUG: "default" } as const;
const time = new Intl.DateTimeFormat("sv-SE", { dateStyle: "short", timeStyle: "medium", hourCycle: "h23" });

async function copyLine(text: string) {
  if (navigator.clipboard?.writeText) return navigator.clipboard.writeText(text);
  // 局域网 HTTP 环境可能仅提供传统的选区复制接口.
  const area = document.createElement("textarea");
  area.className = "sr-only";
  area.value = text;
  document.body.append(area);
  try {
    area.select();
    if (!document.execCommand("copy")) throw new Error();
  } finally {
    area.remove();
  }
}

function LogDetails({ row }: { row: LogEntry }) {
  const [feedback, setFeedback] = useState("");
  useEffect(() => {
    if (!feedback) return;
    const timer = setTimeout(() => setFeedback(""), 2000);
    return () => clearTimeout(timer);
  }, [feedback]);
  async function copy() {
    try {
      await copyLine(logLines([row]));
      setFeedback("已复制");
    } catch {
      setFeedback("复制失败");
    }
  }

  return (
    <div className="log-details">
      <dl>
        <div><dt>操作</dt><dd>{row.action}</dd></div>
        <div><dt>结果</dt><dd>{row.result}</dd></div>
        {row.reason && <div><dt>原因</dt><dd>{row.reason}</dd></div>}
        {row.status !== undefined && <div><dt>HTTP 状态码</dt><dd>{row.status}</dd></div>}
        {row.durationMs !== undefined && <div><dt>耗时</dt><dd>{row.durationMs} ms</dd></div>}
        {row.count !== undefined && <div><dt>次数</dt><dd>{row.count}</dd></div>}
        {row.exitCode !== undefined && <div><dt>退出码</dt><dd>{row.exitCode}</dd></div>}
        {row.sizeBytes !== undefined && <div><dt>文件大小</dt><dd>{row.sizeBytes} B</dd></div>}
        {row.version && <div><dt>版本</dt><dd>{row.version}</dd></div>}
        {row.requestId && <div><dt>请求编号</dt><dd>{row.requestId}</dd></div>}
        <div><dt>原始时间</dt><dd>{row.time}</dd></div>
      </dl>
      <Button size="sm" variant="secondary" onPress={copy}><Icon name="copy" />{feedback || "复制日志"}</Button>
    </div>
  );
}

export function LogRows({ rows }: { rows: LogEntry[] }) {
  const [expanded, setExpanded] = useState("");
  const duplicates = new Map<string, number>();
  return (
    <div>
      <div className="log-grid log-columns">
        <span>时间</span><span>级别</span><span>模块</span><span>内容</span>
      </div>
      {rows.map(row => {
        // 自动刷新时前面会插入新日志. 使用记录内容及重复序号稳定定位展开项.
        const line = logLines([row]);
        const serial = duplicates.get(line) ?? 0;
        duplicates.set(line, serial + 1);
        const key = serial + line;
        const open = expanded === key;
        return (
          <div className="log-entry" key={key}>
            <button type="button" className="log-row log-grid" aria-expanded={open}
              onClick={() => setExpanded(open ? "" : key)}>
              <time dateTime={row.time}><Icon name="chevron" />{time.format(Date.parse(row.time))}</time>
              <Chip color={colors[row.level]} variant="soft">{row.level}</Chip>
              <span>{modules[row.module]}</span>
              <span className="log-message">{row.message}</span>
            </button>
            {open && <LogDetails row={row} />}
          </div>
        );
      })}
    </div>
  );
}
