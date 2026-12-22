import type { Definition, Snapshot, Task } from "../api/tasks.ts";
import { decode, encode, type Rule } from "./plans.ts";

export type Fields = Omit<Definition, "plans" | "timeout"> & { plans: Rule[]; timeout: string };
export type Draft = { base?: Task; timezone: string; initial: Fields; fields: Fields };

export function edit(timezone: string, task?: Task): Draft {
  const fields: Fields = {
    name: task?.name ?? "", code: task?.code ?? "", interpreter: task?.interpreter ?? "sh",
    timeout: String(task?.timeout ?? 10), plans: task?.plans.map(decode) ?? [],
  };
  return { base: task, timezone: task?.timezone ?? timezone, initial: fields, fields };
}

export function definition({ fields, base, timezone }: Draft) {
  return {
    id: base?.id ?? "", revision: base?.revision ?? "", timezone, name: fields.name.trim(), code: fields.code,
    interpreter: fields.interpreter, timeout: Number(fields.timeout), plans: fields.plans.map(encode),
  };
}

export function changed({ initial, fields }: Draft) {
  if (initial === fields) return false;
  return initial.name !== fields.name || initial.code !== fields.code || initial.timeout !== fields.timeout
    || initial.interpreter !== fields.interpreter || JSON.stringify(initial.plans.map(encode)) !== JSON.stringify(fields.plans.map(encode));
}

export function problem({ name, code, interpreter, timeout, plans }: Fields, snapshot: Snapshot, base?: Task) {
  if (!name.trim()) return "请输入任务名称";
  if ([...name.trim()].length > 80) return "任务名称最多 80 个字符";
  if (/\p{Cc}/u.test(name.trim())) return "请移除任务名称中的控制字符";
  if (!code.trim()) return "请输入脚本内容";
  if (code.includes("\0")) return "请移除脚本中的空字符";
  if (new TextEncoder().encode(code).length > 65536) return "脚本内容最多 64 KiB";
  // 解释器被卸载后仍可关闭该任务的计划, 保留已有脚本和解释器.
  if (!snapshot.interpreters.includes(interpreter) && (base?.interpreter !== interpreter || plans.some(p => p.enabled))) {
    return base?.interpreter === interpreter ? "请选择已安装的解释器或关闭全部计划" : "请选择已安装的解释器";
  }
  if (!Number.isInteger(Number(timeout)) || Number(timeout) < 1 || Number(timeout) > 1440) {
    return "超时时间为 1 到 1440 分钟的整数";
  }
  return "";
}
