import { Button } from "@heroui/react";
import { useEffect, useState } from "react";
import { Icon } from "./Icon";

async function copyText(text: string) {
  if (navigator.clipboard?.writeText) return navigator.clipboard.writeText(text);
  // 局域网 HTTP 使用选区复制. 弹窗有焦点限制, 选区应留在弹窗内部.
  const active = document.activeElement;
  const area = document.createElement("textarea");
  area.className = "sr-only";
  area.readOnly = true;
  area.value = text;
  (active?.closest('[role="dialog"]') ?? document.body).append(area);
  try {
    area.select();
    if (!document.execCommand("copy")) throw new Error();
  } finally {
    area.remove();
    if (active instanceof HTMLElement) active.focus({ preventScroll: true });
  }
}

export function CopyButton({ text, label }: { text: string; label: string }) {
  const [feedback, setFeedback] = useState("");
  useEffect(() => {
    if (!feedback) return;
    const timer = setTimeout(() => setFeedback(""), 2000);
    return () => clearTimeout(timer);
  }, [feedback]);
  async function copy() {
    try {
      await copyText(text);
      setFeedback("已复制");
    } catch {
      setFeedback("复制失败");
    }
  }
  return (
    <Button size="sm" variant="secondary" onPress={copy}>
      <Icon name="copy" /><span aria-live="polite">{feedback || label}</span>
    </Button>
  );
}
