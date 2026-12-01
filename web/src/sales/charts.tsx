// The pipeline charts in plain SVG: columns (one series, or a group of two
// with a legend) and horizontal bars. Thin marks from one baseline, hairline
// grid, a tooltip on hover and keyboard focus, and a table view of the same
// numbers behind every chart.

import { useEffect, useRef, useState, type ReactNode } from "react";

import { bandLayout, columnPath, countTicks, hbarPath, labelEvery, stack, ticks } from "./chartgeom";

function useWidth(fallback: number): [React.RefObject<HTMLDivElement | null>, number] {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(fallback);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") {
      return;
    }
    const ro = new ResizeObserver(([entry]) => {
      const w = Math.floor(entry.contentRect.width);
      if (w > 0) {
        setWidth(w);
      }
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, width];
}

export interface Series {
  key: string;
  label: string;
  /** slot: the categorical colour slot (1 or 2), fixed per series meaning. */
  slot: 1 | 2;
  values: number[];
}

function Legend({ series }: { series: readonly Series[] }) {
  if (series.length < 2) {
    return null;
  }
  return (
    <ul className="sales-legend">
      {series.map((s) => (
        <li key={s.key}>
          <span className={`sales-swatch sales-fill-${s.slot}`} aria-hidden="true" />
          {s.label}
        </li>
      ))}
    </ul>
  );
}

function ChartFrame({
  title,
  subtitle,
  legend,
  controls,
  table,
  children,
}: {
  title: string;
  subtitle?: ReactNode;
  legend?: ReactNode;
  controls?: ReactNode;
  table: ReactNode;
  children: ReactNode;
}) {
  const [showTable, setShowTable] = useState(false);
  return (
    <figure className="sales-chart">
      <figcaption className="sales-chart-head">
        <span className="sales-chart-title">{title}</span>
        {subtitle && <span className="sales-muted">{subtitle}</span>}
        {controls}
        <button type="button" className="sales-link-btn" aria-pressed={showTable} onClick={() => setShowTable((v) => !v)}>
          {showTable ? "Chart" : "Table"}
        </button>
      </figcaption>
      {legend}
      {showTable ? table : children}
    </figure>
  );
}

const H_PAD = { top: 12, right: 8, bottom: 22, left: 48 };

export function ColumnChart({
  title,
  subtitle,
  categories,
  series,
  format,
  exact,
  extra,
  extraLabel = "Deals",
  counts,
  height = 180,
}: {
  title: string;
  subtitle?: ReactNode;
  categories: readonly string[];
  series: readonly Series[];
  format: (v: number) => string;
  exact: (v: number) => string;
  /** extra: one more line in the tooltip and the table per category (counts). */
  extra?: (i: number) => string;
  extraLabel?: string;
  /** counts: whole numbers — the axis steps by integers. */
  counts?: boolean;
  height?: number;
}) {
  const [ref, width] = useWidth(560);
  const [active, setActive] = useState<number | null>(null);
  const plotW = Math.max(40, width - H_PAD.left - H_PAD.right);
  const plotH = height - H_PAD.top - H_PAD.bottom;
  const max = Math.max(0, ...series.flatMap((s) => s.values));
  const tk = counts ? countTicks(max, height < 150 ? 2 : 4) : ticks(max, 4);
  const top = tk[tk.length - 1];
  const layout = bandLayout(plotW, categories.length, series.length);
  const every = labelEvery(layout.band, 52);
  const y = (v: number) => H_PAD.top + plotH - (v / top) * plotH;
  // The one direct label: the largest value of the first series.
  const first = series[0]?.values ?? [];
  const peak = first.length ? first.indexOf(Math.max(...first)) : -1;

  const table = (
    <div className="sales-table-wrap">
      <table className="sales-table sales-table-compact">
        <thead>
          <tr>
            <th scope="col"> </th>
            {series.map((s) => (
              <th key={s.key} scope="col" className="sales-num">
                {s.label}
              </th>
            ))}
            {extra && <th scope="col" className="sales-num">{extraLabel}</th>}
          </tr>
        </thead>
        <tbody>
          {categories.map((c, i) => (
            <tr key={c}>
              <th scope="row">{c}</th>
              {series.map((s) => (
                <td key={s.key} className="sales-num" title={exact(s.values[i] ?? 0)}>
                  {format(s.values[i] ?? 0)}
                </td>
              ))}
              {extra && <td className="sales-num">{extra(i)}</td>}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );

  return (
    <ChartFrame title={title} subtitle={subtitle} legend={<Legend series={series} />} table={table}>
      <div ref={ref} className="sales-chart-plot" onMouseLeave={() => setActive(null)}>
        <svg width={width} height={height} role="img" aria-label={title}>
          {tk.map((t) => (
            <g key={t}>
              <line className={t === 0 ? "sales-axis" : "sales-grid"} x1={H_PAD.left} x2={H_PAD.left + plotW} y1={y(t)} y2={y(t)} />
              <text className="sales-tick" x={H_PAD.left - 6} y={y(t)} dy="0.32em" textAnchor="end">
                {format(t)}
              </text>
            </g>
          ))}
          {categories.map((c, i) => (
            <g key={c} className={active !== null && active !== i ? "sales-mark-dim" : undefined}>
              {series.map((s, si) => {
                const v = s.values[i] ?? 0;
                const x = H_PAD.left + layout.offset(i, si);
                return <path key={s.key} className={`sales-fill-${s.slot}`} d={columnPath(x, y(v), layout.bar, y(0) - y(v))} />;
              })}
              {i % every === 0 && (
                <text className="sales-tick" x={H_PAD.left + layout.band * (i + 0.5)} y={height - 6} textAnchor="middle">
                  {c}
                </text>
              )}
              {i === peak && first[i] > 0 && (
                <text
                  className="sales-value-label"
                  x={H_PAD.left + layout.offset(i, 0) + layout.bar / 2}
                  y={y(first[i]) - 4}
                  textAnchor="middle"
                >
                  {format(first[i])}
                </text>
              )}
              <rect
                className="sales-hit"
                x={H_PAD.left + layout.band * i}
                y={H_PAD.top}
                width={layout.band}
                height={plotH}
                tabIndex={0}
                aria-label={`${c}: ${series.map((s) => `${s.label} ${exact(s.values[i] ?? 0)}`).join(", ")}${extra ? `, ${extra(i)}` : ""}`}
                onMouseEnter={() => setActive(i)}
                onFocus={() => setActive(i)}
                onBlur={() => setActive(null)}
              />
            </g>
          ))}
        </svg>
        {active !== null && (
          <div
            className="sales-tooltip"
            style={{
              left: Math.min(width - 160, Math.max(0, H_PAD.left + layout.band * (active + 0.5) - 80)),
              top: 0,
            }}
            role="presentation"
          >
            <div className="sales-tooltip-title">{categories[active]}</div>
            {series.map((s) => (
              <div key={s.key} className="sales-tooltip-row">
                <span className={`sales-key sales-stroke-${s.slot}`} aria-hidden="true" />
                <strong title={exact(s.values[active] ?? 0)}>{format(s.values[active] ?? 0)}</strong>
                <span className="sales-muted">{s.label}</span>
              </div>
            ))}
            {extra && <div className="sales-muted">{extra(active)}</div>}
          </div>
        )}
      </div>
    </ChartFrame>
  );
}

export interface BarRow {
  key: string;
  label: string;
  value: number;
  note: string;
  detail?: string;
}

const ROW_H = 28;
const BAR_H = 16;

export function BarChart({
  title,
  subtitle,
  rows,
  format,
  exact,
}: {
  title: string;
  subtitle?: ReactNode;
  rows: readonly BarRow[];
  format: (v: number) => string;
  exact: (v: number) => string;
}) {
  const [ref, width] = useWidth(560);
  const [active, setActive] = useState<number | null>(null);
  const labelW = Math.min(160, Math.max(90, width * 0.28));
  const valueW = 96;
  const plotW = Math.max(20, width - labelW - valueW);
  const max = Math.max(0, ...rows.map((r) => r.value));
  const scale = (v: number) => (max > 0 ? (v / max) * plotW : 0);
  const height = rows.length * ROW_H + 4;

  const table = (
    <div className="sales-table-wrap">
      <table className="sales-table sales-table-compact">
        <thead>
          <tr>
            <th scope="col">Stage</th>
            <th scope="col" className="sales-num">Value</th>
            <th scope="col" className="sales-num">Deals</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.key}>
              <th scope="row">{r.label}</th>
              <td className="sales-num" title={exact(r.value)}>
                {format(r.value)}
              </td>
              <td className="sales-num">{r.note}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );

  return (
    <ChartFrame title={title} subtitle={subtitle} table={table}>
      <div ref={ref} className="sales-chart-plot" onMouseLeave={() => setActive(null)}>
        <svg width={width} height={height} role="img" aria-label={title}>
          <line className="sales-axis" x1={labelW} x2={labelW} y1={0} y2={height} />
          {rows.map((r, i) => {
            const yTop = i * ROW_H + (ROW_H - BAR_H) / 2 + 2;
            const w = scale(r.value);
            return (
              <g key={r.key} className={active !== null && active !== i ? "sales-mark-dim" : undefined}>
                <text className="sales-tick sales-bar-label" x={labelW - 8} y={yTop + BAR_H / 2} dy="0.32em" textAnchor="end">
                  {r.label.length > 22 ? `${r.label.slice(0, 21)}…` : r.label}
                </text>
                <path className="sales-fill-1" d={hbarPath(labelW, yTop, w, BAR_H)} />
                <text className="sales-value-label" x={labelW + w + 6} y={yTop + BAR_H / 2} dy="0.32em">
                  {format(r.value)} <tspan className="sales-tick">· {r.note}</tspan>
                </text>
                <rect
                  className="sales-hit"
                  x={0}
                  y={i * ROW_H}
                  width={width}
                  height={ROW_H}
                  tabIndex={0}
                  aria-label={`${r.label}: ${exact(r.value)}, ${r.note}${r.detail ? `, ${r.detail}` : ""}`}
                  onMouseEnter={() => setActive(i)}
                  onFocus={() => setActive(i)}
                  onBlur={() => setActive(null)}
                />
              </g>
            );
          })}
        </svg>
        {active !== null && rows[active] && (
          <div
            className="sales-tooltip"
            style={{ left: Math.min(width - 180, labelW + 8), top: active * ROW_H + ROW_H }}
            role="presentation"
          >
            <div className="sales-tooltip-title">{rows[active].label}</div>
            <div className="sales-tooltip-row">
              <strong>{exact(rows[active].value)}</strong>
              <span className="sales-muted">{rows[active].note}</span>
            </div>
            {rows[active].detail && <div className="sales-muted">{rows[active].detail}</div>}
          </div>
        )}
      </div>
    </ChartFrame>
  );
}

// ---- stacked columns: one column per category, its segments in a fixed
// order, each segment's colour from a CSS class (the stage palette) ----

export interface StackKey {
  key: string;
  label: string;
  /** className: the class that colours the segment and its swatch. */
  className: string;
}

const S_PAD = { top: 12, right: 8, bottom: 22, left: 40 };
const SEG_GAP = 1.5;

export function StackedColumnChart({
  title,
  subtitle,
  categories,
  keys,
  values,
  controls,
  height = 240,
}: {
  title: string;
  subtitle?: ReactNode;
  categories: readonly string[];
  keys: readonly StackKey[];
  /** values[i][k]: category i, key k (in `keys` order). */
  values: readonly (readonly number[])[];
  controls?: ReactNode;
  height?: number;
}) {
  const [ref, width] = useWidth(560);
  const [active, setActive] = useState<number | null>(null);
  const plotW = Math.max(40, width - S_PAD.left - S_PAD.right);
  const plotH = height - S_PAD.top - S_PAD.bottom;
  const totals = values.map((row) => row.reduce((a, v) => a + Math.max(0, v), 0));
  const tk = countTicks(Math.max(0, ...totals), 4);
  const top = tk[tk.length - 1] || 1;
  const layout = bandLayout(plotW, categories.length, 1);
  const bar = Math.min(layout.band * 0.7, 40);
  const every = labelEvery(layout.band, 52);
  const y = (v: number) => S_PAD.top + plotH - (v / top) * plotH;

  const legend = (
    <ul className="sales-legend sales-legend-wrap">
      {keys.map((k) => (
        <li key={k.key}>
          <span className={`sales-swatch ${k.className}`} aria-hidden="true" />
          {k.label}
        </li>
      ))}
    </ul>
  );

  const table = (
    <div className="sales-table-wrap">
      <table className="sales-table sales-table-compact">
        <thead>
          <tr>
            <th scope="col"> </th>
            {keys.map((k) => (
              <th key={k.key} scope="col" className="sales-num">
                {k.label}
              </th>
            ))}
            <th scope="col" className="sales-num">
              Total
            </th>
          </tr>
        </thead>
        <tbody>
          {categories.map((c, i) => (
            <tr key={c}>
              <th scope="row">{c}</th>
              {keys.map((k, ki) => (
                <td key={k.key} className="sales-num">
                  {values[i]?.[ki] ?? 0}
                </td>
              ))}
              <td className="sales-num">{totals[i]}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );

  return (
    <ChartFrame title={title} subtitle={subtitle} legend={legend} controls={controls} table={table}>
      <div ref={ref} className="sales-chart-plot" onMouseLeave={() => setActive(null)}>
        <svg width={width} height={height} role="img" aria-label={title}>
          {tk.map((t) => (
            <g key={t}>
              <line className={t === 0 ? "sales-axis" : "sales-grid"} x1={S_PAD.left} x2={S_PAD.left + plotW} y1={y(t)} y2={y(t)} />
              <text className="sales-tick" x={S_PAD.left - 6} y={y(t)} dy="0.32em" textAnchor="end">
                {t}
              </text>
            </g>
          ))}
          {categories.map((c, i) => {
            const x = S_PAD.left + layout.band * i + (layout.band - bar) / 2;
            const segs = stack(values[i] ?? []);
            // The topmost non-empty segment gets the rounded end.
            let last = -1;
            segs.forEach((s, si) => {
              if (s.y1 > s.y0) {
                last = si;
              }
            });
            return (
              <g key={c} className={active !== null && active !== i ? "sales-mark-dim" : undefined}>
                {segs.map((s, si) => {
                  if (s.y1 <= s.y0) {
                    return null;
                  }
                  const yTop = y(s.y1);
                  // A thin surface gap between neighbouring segments.
                  const h = Math.max(0.5, y(s.y0) - yTop - (si === 0 ? 0 : SEG_GAP));
                  return si === last ? (
                    <path key={keys[si]?.key ?? si} className={keys[si]?.className} d={columnPath(x, yTop, bar, h)} />
                  ) : (
                    <rect key={keys[si]?.key ?? si} className={keys[si]?.className} x={x} y={yTop} width={bar} height={h} />
                  );
                })}
                {i % every === 0 && (
                  <text className="sales-tick" x={S_PAD.left + layout.band * (i + 0.5)} y={height - 6} textAnchor="middle">
                    {c}
                  </text>
                )}
                {i === categories.length - 1 && totals[i] > 0 && (
                  <text className="sales-value-label" x={x + bar / 2} y={y(totals[i]) - 4} textAnchor="middle">
                    {totals[i]}
                  </text>
                )}
                <rect
                  className="sales-hit"
                  x={S_PAD.left + layout.band * i}
                  y={S_PAD.top}
                  width={layout.band}
                  height={plotH}
                  tabIndex={0}
                  aria-label={`${c}: ${keys.map((k, ki) => `${k.label} ${values[i]?.[ki] ?? 0}`).join(", ")}, total ${totals[i]}`}
                  onMouseEnter={() => setActive(i)}
                  onFocus={() => setActive(i)}
                  onBlur={() => setActive(null)}
                />
              </g>
            );
          })}
        </svg>
        {active !== null && (
          <div
            className="sales-tooltip"
            style={{
              left: Math.min(width - 170, Math.max(0, S_PAD.left + layout.band * (active + 0.5) + (active > categories.length / 2 ? -190 : 20))),
              top: 0,
            }}
            role="presentation"
          >
            <div className="sales-tooltip-title">
              {categories[active]} · {totals[active]} in all
            </div>
            {[...keys].reverse().map((k) => {
              const ki = keys.indexOf(k);
              return (
                <div key={k.key} className="sales-tooltip-row">
                  <span className={`sales-swatch ${k.className}`} aria-hidden="true" />
                  <strong className="sales-tooltip-num">{values[active]?.[ki] ?? 0}</strong>
                  <span className="sales-muted">{k.label}</span>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </ChartFrame>
  );
}
