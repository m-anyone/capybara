import { Meter } from "@heroui/react";

type Props = { label: string } & (
  | { percent?: number; detail: string }
  | { usage?: { used: number; total: number }; format: (bytes: number) => string }
);

export function ResourceMeter(props: Props) {
  const { label } = props;
  const capacity = "format" in props;
  const usage = capacity ? props.usage : { used: props.percent, total: 100 };
  if (!usage || typeof usage.used !== "number" || !(usage.total > 0 && usage.used >= 0 && usage.used <= usage.total)) {
    return <div className="resource-heading"><span>{label}</span><span>暂不可用</span></div>;
  }

  return (
    <Meter value={usage.used} maxValue={usage.total} aria-label={label}
      formatOptions={{ style: "percent", maximumFractionDigits: capacity ? 0 : 1 }}>
      <div className="resource-heading">
        <span>{label} <Meter.Output /></span>
        <span>{capacity ? `${props.format(usage.used)} / ${props.format(usage.total)}` : props.detail}</span>
      </div>
      <Meter.Track><Meter.Fill /></Meter.Track>
    </Meter>
  );
}
