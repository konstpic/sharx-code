import { useState, useRef, useId, useEffect, type ReactNode } from "react";
import {
  ArrowDownRight,
  ArrowUpRight,
  Activity,
  Clock3,
  type LucideIcon,
} from "lucide-react";
import { display, segments, speedUnit, valid, type Value } from "./model";
import s from "./monitor.module.css";

type Line = { label: string; color: string; values: Value[]; current: Value };
const fire = "var(--mon-fire)",
  amber = "var(--mon-amber)";

function Area({
  values,
  x,
  y,
  floor,
  color,
  small,
}: {
  values: Value[];
  x: (i: number) => number;
  y: (n: number) => number;
  floor: number;
  color: string;
  small?: boolean;
}) {
  const id = useId().replace(/:/g, "");
  return (
    <>
      <defs>
        <linearGradient id={id} x2="0" y2="1">
          <stop stopColor={color} stopOpacity=".3" />
          <stop offset="1" stopColor={color} stopOpacity=".005" />
        </linearGradient>
      </defs>
      {segments(values).map((part) => {
        const first = part[0],
          last = part[part.length - 1];
        const d = part
          .map(({ value, index }, i) => {
            if (!i) return `M${x(index)} ${y(value)}`;
            const prev = part[i - 1],
              dx = (x(index) - x(prev.index)) * 0.36;
            return `C${x(prev.index) + dx} ${y(prev.value)} ${x(index) - dx} ${y(value)} ${x(index)} ${y(value)}`;
          })
          .join(" ");
        const end = last.index === values.length - 1;
        return (
          <g key={first.index}>
            {part.length > 1 && (
              <>
                <path
                  d={`${d} V${floor} H${x(first.index)} Z`}
                  fill={`url(#${id})`}
                />
                <path
                  d={d}
                  stroke={color}
                  strokeWidth={small ? 1.6 : 2}
                  strokeLinejoin="round"
                  strokeLinecap="round"
                  vectorEffect="non-scaling-stroke"
                  fill="none"
                />
              </>
            )}
            {(part.length === 1 || end) && (
              <g>
                {end && (
                  <circle
                    cx={x(last.index)}
                    cy={y(last.value)}
                    r={small ? 4.6 : 6}
                    fill={color}
                    opacity=".22"
                  />
                )}
                <circle
                  cx={x(last.index)}
                  cy={y(last.value)}
                  r={end ? 2.9 : 2}
                  fill={color}
                  stroke="var(--mon-card)"
                />
              </g>
            )}
          </g>
        );
      })}
    </>
  );
}

export function Spark({
  values,
  color = fire,
  compact = false,
}: {
  values: Value[];
  color?: string;
  compact?: boolean;
}) {
  const known = values.filter(valid);
  if (!known.length) return null;
  const min = Math.min(...known),
    max = Math.max(...known);
  return (
    <svg
      aria-hidden
      className={compact ? s.tiny : s.spark}
      viewBox="0 0 130 58"
      preserveAspectRatio="none"
    >
      <Area
        values={values}
        color={color}
        x={(i) =>
          values.length === 1 ? 64 : 3 + (122 * i) / (values.length - 1)
        }
        y={(v) => (max === min ? 29 : 47 - (37 * (v - min)) / (max - min))}
        floor={58}
        small
      />
    </svg>
  );
}

export function Kpi({
  icon: Icon,
  name,
  value,
  unit,
  detail,
  series,
  color = fire,
}: {
  icon: LucideIcon;
  name: string;
  value: string;
  unit?: string;
  detail: ReactNode;
  series: Value[];
  color?: string;
}) {
  return (
    <section className={s.kpi}>
      <div className={s.metric}>
        <Icon size={16} />
        {name}
      </div>
      <div className={s.big}>
        {value}
        <span>{value === "—" ? "" : unit}</span>
      </div>
      <div className={s.caption}>{detail}</div>
      <Spark values={series} color={color} />
    </section>
  );
}

function ticks(max: number) {
  const step = 10 ** Math.floor(Math.log10((max || 1) / 4));
  return step * Math.ceil(max / 4 / step) * 4 || 1;
}

export function Chart({
  title,
  lines,
  unit,
  times,
  period,
  ru,
  mini,
  percent,
  info,
  throughput = false,
}: {
  title: string;
  lines: Line[];
  unit: string;
  times: number[];
  period: string;
  ru: boolean;
  mini?: boolean;
  percent?: boolean;
  info?: string;
  throughput?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [size, resize] = useState([460, 200]);
  const [hover, setHover] = useState<number | null>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ob = new ResizeObserver(() =>
      resize([el.clientWidth, el.clientHeight]),
    );
    ob.observe(el);
    return () => ob.disconnect();
  }, []);
  const [w, h] = size,
    r = w - 9,
    b = h - 26;
  const peak = Math.max(0, ...lines.flatMap((a) => a.values).filter(valid));
  const max = percent ? 100 : ticks(peak);
  const prec = throughput || max < 5 ? 2 : 1;
  const labels = Array.from({ length: 5 }, (_, i) =>
    display((max * i) / 4, ru, max < 1 ? 4 : 2),
  );
  const left = Math.max(30, 10 + Math.max(...labels.map((t) => t.length)) * 7);
  const x = (i: number) =>
    times.length < 2
      ? (left + r) / 2
      : left + ((r - left) * i) / (times.length - 1);
  const y = (v: number) => b - ((b - 11) * v) / max;
  const intervals = Math.min(times.length - 1, w > 490 ? 6 : w > 310 ? 4 : 3);
  const locale = ru ? "ru-RU" : "en-GB";
  const days = times.length > 1 && times.at(-1)! - times[0] > 86400000;
  const clock = new Intl.DateTimeFormat(
    locale,
    days
      ? { day: "numeric", month: "short" }
      : { hour: "2-digit", minute: "2-digit", hour12: false },
  );
  const i = hover != null && hover < times.length ? hover : null;
  const units = (v: Value) => (valid(v) ? unit : "");
  const hasData = lines.some((line) => line.values.some(valid));
  return (
    <section className={s.chart}>
      <div className={s.head}>
        <h2>{title}</h2>
        <span>
          <Clock3 size={15} />
          {period}
        </span>
      </div>
      <div className={s.legend}>
        {lines.map((l, j) => {
          const Icon =
            lines.length === 1
              ? Activity
              : j === 0
                ? ArrowUpRight
                : ArrowDownRight;
          return (
            <div key={l.label}>
              <div className={s.metric}>
                <Icon size={16} color={l.color} />
                {l.label}
              </div>
              <strong>
                {display(l.current, ru, prec)} <span>{units(l.current)}</span>
              </strong>
            </div>
          );
        })}
      </div>
      <div
        className={s.graph}
        ref={ref}
        tabIndex={hasData ? 0 : -1}
        role="img"
        aria-label={
          title +
          " · " +
          period +
          " · " +
          lines
            .map(
              (l) =>
                l.label +
                " " +
                display(l.current, ru, prec) +
                " " +
                units(l.current),
            )
            .join(", ")
        }
        onPointerMove={(e) => {
          if (hasData)
            setHover(
              Math.min(
                times.length - 1,
                Math.max(
                  0,
                  Math.round(
                    ((e.clientX -
                      e.currentTarget.getBoundingClientRect().left -
                      left) /
                      (r - left)) *
                      (times.length - 1),
                  ),
                ),
              ),
            );
        }}
        onPointerLeave={() => setHover(null)}
        onBlur={() => setHover(null)}
        onFocus={() => setHover(times.length - 1)}
        onKeyDown={(e) => {
          if (e.key === "Escape") setHover(null);
          if (["ArrowLeft", "ArrowRight"].includes(e.key)) {
            e.preventDefault();
            setHover(
              Math.min(
                times.length - 1,
                Math.max(
                  0,
                  (i ?? times.length - 1) + (e.key === "ArrowLeft" ? -1 : 1),
                ),
              ),
            );
          }
        }}
      >
        {hasData && w > 80 && h > 50 ? (
          <svg viewBox={`0 0 ${w} ${h}`} aria-hidden="true">
            {labels.map((v, j) => (
              <g key={j}>
                <path
                  stroke="var(--mon-grid)"
                  strokeWidth=".85"
                  strokeDasharray="3 4"
                  d={`M${left} ${y((max * j) / 4)}H${r}`}
                />
                <text x={left - 8} y={y((max * j) / 4) + 4} textAnchor="end">
                  {v}
                </text>
              </g>
            ))}
            {intervals > 0 &&
              Array.from({ length: intervals + 1 }, (_, j) => {
                const pos = Math.round(((times.length - 1) * j) / intervals);
                return (
                  <text
                    key={j}
                    x={x(pos)}
                    y={h - 4}
                    textAnchor={
                      j === 0 ? "start" : j === intervals ? "end" : "middle"
                    }
                  >
                    {clock.format(times[pos])}
                  </text>
                );
              })}
            {lines.map((l) => (
              <Area
                key={l.label}
                values={l.values}
                x={x}
                y={y}
                floor={b}
                color={l.color}
              />
            ))}
            {i !== null && (
              <g>
                <path
                  d={`M${x(i)} 5V${b}`}
                  stroke="var(--mon-muted)"
                  strokeDasharray="3 4"
                />
                {lines.map((l) => {
                  const n = l.values[i];
                  return valid(n) ? (
                    <circle
                      key={l.label}
                      cx={x(i)}
                      cy={y(n)}
                      r="4"
                      fill={l.color}
                      stroke="var(--mon-fg)"
                    />
                  ) : null;
                })}
              </g>
            )}
          </svg>
        ) : (
          <div className={s.empty}>
            {ru
              ? "Нет замеров за этот период"
              : "No measurements in this period"}
          </div>
        )}
        {i !== null && hasData && (
          <div
            role="tooltip"
            className={s.tooltip}
            style={
              x(i) > w / 2
                ? { right: Math.max(4, w - x(i) + 7) }
                : { left: Math.max(4, x(i) + 7) }
            }
          >
            {new Date(times[i]).toLocaleString(locale, {
              day: "2-digit",
              month: "short",
              hour: "2-digit",
              minute: "2-digit",
              hour12: false,
            })}
            {lines.map((l) => (
              <div key={l.label}>
                <span>{l.label}</span>
                <b>
                  {display(l.values[i], ru, prec)} {units(l.values[i])}
                </b>
              </div>
            ))}
          </div>
        )}
      </div>
      {info && !mini && <div className={s.footnote}>{info}</div>}
    </section>
  );
}

export function Traffic({
  up,
  down,
  upRate,
  downRate,
  ru,
  ...props
}: {
  up: Value[];
  down: Value[];
  upRate: Value;
  downRate: Value;
  times: number[];
  ru: boolean;
  period: string;
  info: string;
}) {
  const { name, scale } = speedUnit([...up, ...down, upRate, downRate], ru);
  return (
    <Chart
      title={ru ? "Скорость трафика" : "Traffic rate"}
      lines={[
        {
          label: ru ? "Отдача" : "Upload",
          color: fire,
          current: scale(upRate),
          values: up.map(scale),
        },
        {
          label: ru ? "Загрузка" : "Download",
          color: amber,
          current: scale(downRate),
          values: down.map(scale),
        },
      ]}
      throughput
      unit={name}
      ru={ru}
      {...props}
    />
  );
}
