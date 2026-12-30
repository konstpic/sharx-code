import {
  createContext,
  useContext,
  type ReactNode,
  type CSSProperties,
} from "react";
import type { TileSettings } from "@/lib/dashboardBuilder";
import { resolveAccent } from "@/lib/dashboardStyle";
import { useTileBox } from "../dashboard/useTileBox";
import s from "./monitor.module.css";

export const MonitorTiles = createContext<Record<string, ReactNode>>({});
const Appearance = createContext<TileSettings | undefined>(undefined);
export const useMonitorAppearance = () => useContext(Appearance);

export function MonitorTile({
  widget,
  settings,
}: {
  widget: string;
  settings?: TileSettings;
}) {
  const tiles = useContext(MonitorTiles);
  const box = useTileBox();
  const color = resolveAccent(settings?.style, settings?.color);
  const vars = {
    ...(color ? { "--mon-fire": color } : {}),
    ...(settings?.style?.accent2
      ? { "--mon-amber": "var(--tile-accent2,var(--accent-ambient))" }
      : {}),
  } as CSSProperties;
  return (
    <Appearance.Provider value={settings}>
      <div
        data-atom={widget}
        data-title-hidden={box.hideTitle || settings?.showTitle === false}
        style={vars}
        className={s.embedded}
      >
        {tiles[widget] ?? <div className={s.empty}>{box.title}</div>}
      </div>
    </Appearance.Provider>
  );
}
