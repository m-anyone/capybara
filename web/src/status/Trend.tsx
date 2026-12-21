import { useId } from "react";
import { windowMs, type Point } from "./history";

type Series = "cpu" | "memory" | "download" | "upload";
type Coordinate = { x: number; y: number };

// 右端对齐最近一次刷新. 只连接连续有效的读数, 避免把缺失的样本画成零值.
function segments(history: Point[], key: Series, ceiling: number) {
  const now = history.at(-1)!.time;
  const lines: Coordinate[][] = [];
  let line: Coordinate[] = [];
  for (const point of history) {
    const value = point[key];
    if (value === undefined) {
      line = [];
      continue;
    }
    if (!line.length) lines.push(line);
    line.push({ x: 300 * (1 - (now - point.time) / windowMs), y: 60 * (1 - value / ceiling) });
  }
  return lines;
}

interface Props {
  history: Point[];
  series: Series[];
  ceiling?: number;
}

export function Trend({ history, series, ceiling = 100 }: Props) {
  const id = useId();
  return (
    <svg className="status-trend" viewBox="0 0 300 60" preserveAspectRatio="none" aria-hidden="true">
      <path d="M0 0H300 M0 30H300 M0 60H300" stroke="var(--separator)" strokeDasharray="3 4"
        vectorEffect="non-scaling-stroke" />
      {series.map(key => (
        <g key={key} data-series={key}>
          <defs>
            <linearGradient id={`${id}-${key}`} x2="0" y2="1">
              <stop stopColor="currentColor" stopOpacity=".22" />
              <stop offset="1" stopColor="currentColor" stopOpacity=".02" />
            </linearGradient>
          </defs>
          {segments(history, key, ceiling).map(line => {
            const first = line[0];
            const end = line.at(-1)!;
            const path = "M" + line.map(({ x, y }) => `${x} ${y}`).join("L");
            return (
              <g key={first.x}>
                <path d={`${path}V60H${first.x}Z`} fill={`url(#${id}-${key})`} />
                <path d={path} stroke="currentColor" strokeWidth="2" strokeLinejoin="round"
                  vectorEffect="non-scaling-stroke" fill="none" />
                {(end.x === 300 || line.length === 1) && (
                  <circle cx={end.x} cy={end.y} r="1" fill="currentColor" stroke="currentColor"
                    strokeWidth="4" vectorEffect="non-scaling-stroke" />
                )}
              </g>
            );
          })}
        </g>
      ))}
    </svg>
  );
}
