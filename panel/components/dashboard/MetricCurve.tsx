import { useId } from "react";
import type { Value } from "../monitor/model";
import { curvePaths } from "./smoothSeries";

/** Shared by the monitor, editable metric tiles and their live previews. */
export function MetricCurve({
  values,
  x,
  y,
  floor,
  color,
  small,
  fill = true,
  markers = false,
  strokeWidth,
  curve = "smooth",
}: {
  values: Value[];
  x: (i: number) => number;
  y: (n: number) => number;
  floor: number;
  color: string;
  small?: boolean;
  fill?: boolean;
  markers?: boolean;
  strokeWidth?: number;
  curve?: "smooth" | "linear" | "step";
}) {
  const id = useId().replace(/:/g, "");
  return (
    <>
      {fill && (
        <defs>
          <linearGradient id={id} x2="0" y2="1">
            <stop stopColor={color} stopOpacity=".3" />
            <stop offset="1" stopColor={color} stopOpacity=".005" />
          </linearGradient>
        </defs>
      )}
      {curvePaths(values, x, y, curve).map(({ part, first, last, d, end }) => {
        return (
          <g key={first.index}>
            {part.length > 1 && (
              <>
                {fill && (
                  <path
                    d={`${d} V${floor} H${x(first.index)} Z`}
                    fill={`url(#${id})`}
                  />
                )}
                <path
                  d={d}
                  stroke={color}
                  strokeWidth={strokeWidth ?? (small ? 1.6 : 2)}
                  strokeLinejoin="round"
                  strokeLinecap="round"
                  vectorEffect="non-scaling-stroke"
                  fill="none"
                />
              </>
            )}
            {markers &&
              part.length > 1 &&
              part.map(({ index, value }) =>
                index === values.length - 1 ? null : (
                  <circle
                    key={index}
                    cx={x(index)}
                    cy={y(value)}
                    r={small ? 1.7 : 2.5}
                    fill={color}
                  />
                ),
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
                  stroke="var(--mon-card,var(--bg-elevated))"
                />
              </g>
            )}
          </g>
        );
      })}
    </>
  );
}
