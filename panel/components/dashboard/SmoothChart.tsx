"use client";
import { useId, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { formatMetric, type DashboardMetric } from "@/lib/dashboardMetrics";
import type { TileSettings } from "@/lib/dashboardBuilder";
import type { ResolvedStyle } from "@/lib/dashboardStyle";
import { ChartTooltip } from "./viz";
import { useElementBox } from "./useTileBox";
import { MetricCurve } from "./MetricCurve";
import { nearestTime, smoothSeries } from "./smoothSeries";

const clock = new Intl.DateTimeFormat(undefined, {
  hourCycle: "h23",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
});

type Props = {
  metrics: DashboardMetric[];
  settings: TileSettings;
  style: ResolvedStyle;
  colorOf: (index: number) => string;
  fill: boolean;
};

export function SmoothChart({
  metrics,
  settings,
  style,
  colorOf,
  fill,
}: Props) {
  const { t } = useTranslation();
  const { ref, width, height } = useElementBox();
  const clip = useId().replace(/:/g, "");
  const tooltipId = useId();
  const [announce, setAnnounce] = useState(false);
  const [cursor, setCursor] = useState<number | null>(null);
  const { lines, times, peak } = useMemo(
    () => smoothSeries(metrics, style.spark.window),
    [metrics, style.spark.window],
  );
  if (!times.length)
    return (
      <div className="grid min-h-0 flex-1 place-items-center text-center text-xs text-[var(--fg-muted)]">
        {t("pages.builder.awaitSamples")}
      </div>
    );
  const first = metrics[0];
  const compact = width < 260 || height < 130;
  const status = first.unit === "status";
  const fixed =
    settings.fixedScale && (settings.max ?? 100) > (settings.min ?? 0);
  const min = fixed ? (settings.min ?? 0) : 0;
  const max = fixed
    ? (settings.max ?? 100)
    : first.unit === "percent"
      ? Math.max(100, peak)
      : Math.max(1, peak);
  const format = (metric: DashboardMetric, value: number) =>
    formatMetric({ ...metric, value }, settings.precision);
  const intervals = compact ? 2 : 4;
  const labels = Array.from({ length: intervals + 1 }, (_, i) => {
    const value = min + ((max - min) * i) / intervals;
    return { value, label: format(first, value) };
  });
  const labelsFit =
    !compact &&
    !status &&
    new Set(labels.map((x) => x.label)).size === labels.length;
  const left = labelsFit
    ? Math.min(
        width * 0.35,
        Math.max(...labels.map((x) => x.label.length)) * 6.4 + 10,
      )
    : 7;
  const right = Math.max(left + 1, width - 8),
    top = 8,
    bottom = Math.max(top + 1, height - (compact ? 8 : 24));
  const start = times[0],
    end = times[times.length - 1];
  const x = (ts: number) =>
    start === end
      ? (left + right) / 2
      : left + ((ts - start) / (end - start)) * (right - left);
  const y = (value: number) =>
    bottom - ((value - min) / (max - min)) * (bottom - top);
  const focus =
    cursor == null ? null : times[Math.min(cursor, times.length - 1)];
  const rows =
    focus == null
      ? []
      : lines.flatMap(({ metric, times, values }, i) => {
          const value = values[times.indexOf(focus)];
          return value == null
            ? []
            : [
                {
                  value,
                  name: metric.label,
                  dataKey: metric.id,
                  color: colorOf(i),
                  metric,
                },
              ];
        });
  const timeTicks = Math.min(times.length - 1, Math.floor((right - left) / 96));

  return (
    <div ref={ref} className="relative min-h-0 min-w-0 flex-1">
      <div
        className="absolute inset-0"
        role="img"
        aria-describedby={focus == null ? undefined : tooltipId}
        aria-label={metrics
          .map((m) => m.label + " " + formatMetric(m, settings.precision))
          .join(", ")}
        tabIndex={0}
        onFocus={() => {
          setAnnounce(true);
          setCursor(times.length - 1);
        }}
        onBlur={() => setCursor(null)}
        onKeyDown={(e) => {
          if (e.key === "Escape") setCursor(null);
          if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
            e.preventDefault();
            setAnnounce(true);
            setCursor(
              Math.max(
                0,
                Math.min(
                  times.length - 1,
                  (cursor ?? times.length - 1) +
                    (e.key === "ArrowLeft" ? -1 : 1),
                ),
              ),
            );
          }
        }}
        onPointerMove={(e) => {
          setAnnounce(false);
          const local =
            e.clientX - e.currentTarget.getBoundingClientRect().left;
          setCursor(
            nearestTime(
              times,
              start + ((local - left) / (right - left)) * (end - start),
            ),
          );
        }}
        onPointerLeave={() => setCursor(null)}
      >
        {width > 20 && height > 18 && (
          <svg
            aria-hidden
            className="absolute inset-0 h-full w-full"
            viewBox={`0 0 ${width} ${height}`}
            fontSize={10}
            fill="var(--fg-subtle)"
          >
            <defs>
              <clipPath id={clip}>
                <rect
                  x={left - 6}
                  y={top - 6}
                  width={right - left + 12}
                  height={bottom - top + 12}
                />
              </clipPath>
            </defs>
            {labels.map(({ value, label }, i) => (
              <g key={i}>
                {style.grid && (
                  <path
                    d={`M${left} ${y(value)}H${right}`}
                    stroke="color-mix(in oklab,var(--fg) 10%,transparent)"
                  />
                )}
                {labelsFit && (
                  <text textAnchor="end" x={left - 7} y={y(value) + 3}>
                    {label}
                  </text>
                )}
              </g>
            ))}
            {!compact &&
              Array.from({ length: timeTicks + 1 }, (_, i) => {
                const ts = timeTicks
                  ? start + ((end - start) * i) / timeTicks
                  : start;
                return (
                  <text
                    key={i}
                    x={x(ts)}
                    y={height - 4}
                    textAnchor={
                      !timeTicks
                        ? "middle"
                        : i === 0
                          ? "start"
                          : i === timeTicks
                            ? "end"
                            : "middle"
                    }
                  >
                    {clock.format(ts)}
                  </text>
                );
              })}
            <g clipPath={`url(#${clip})`}>
              {lines.map(({ metric, times, values }, i) => (
                <MetricCurve
                  key={metric.id}
                  values={values}
                  x={(index) => x(times[index])}
                  y={y}
                  floor={bottom}
                  color={colorOf(i)}
                  small={compact}
                  fill={fill && style.spark.fill}
                  markers={style.spark.markers}
                  curve={style.spark.curve}
                  strokeWidth={
                    style.spark.strokeWidth === 1.8
                      ? undefined
                      : style.spark.strokeWidth
                  }
                />
              ))}
              {focus != null && (
                <g>
                  <path
                    d={`M${x(focus)} ${top}V${bottom}`}
                    stroke="var(--fg-muted)"
                    strokeDasharray="3 4"
                  />
                  {rows.map((row) => (
                    <circle
                      key={row.dataKey}
                      cx={x(focus)}
                      cy={y(row.value)}
                      r={4}
                      fill={row.color}
                      stroke="var(--bg-elevated)"
                    />
                  ))}
                </g>
              )}
            </g>
          </svg>
        )}
      </div>
      <span className="sr-only" aria-live="polite" aria-atomic="true">
        {announce && focus != null
          ? [
              new Date(focus).toLocaleString(),
              ...rows.map(
                ({ metric, value }) =>
                  metric.label + " " + format(metric, value),
              ),
            ].join(", ")
          : ""}
      </span>
      {focus != null && (
        <div
          id={tooltipId}
          className="pointer-events-none absolute top-0 max-w-full"
          role="tooltip"
          style={
            width < 360
              ? { left: 0, right: 0 }
              : x(focus) > width / 2
                ? { right: width - x(focus) + 5 }
                : { left: x(focus) + 5 }
          }
        >
          <ChartTooltip
            active
            payload={rows}
            label={focus}
            format={(v: number, p: { metric: DashboardMetric }) =>
              format(p.metric, v)
            }
          />
        </div>
      )}
    </div>
  );
}
