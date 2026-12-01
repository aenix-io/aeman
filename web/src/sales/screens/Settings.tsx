// Settings: the thresholds and rhythm of the method, the weekly targets, the report currency and
// FX table, the Pipedrive targets, and the research rules the agent follows.

import { useState } from "react";

import { salesApi } from "../api";
import { AsyncButton, Field } from "../components";
import { useSales } from "../context";
import type { Settings } from "../types";

interface FxRow {
  code: string;
  rate: string;
}

function num(v: string): number {
  const n = Number(v);
  return Number.isFinite(n) ? n : 0;
}

function optNum(v: string): number | undefined {
  return v.trim() === "" ? undefined : num(v);
}

export function SettingsScreen() {
  const { state, canWrite, run, toast } = useSales();
  const s = state.settings;
  const [v, setV] = useState({
    stale_days: String(s.stale_days),
    connect_after_touches: String(s.connect_after_touches),
    connect_after_reactions: String(s.connect_after_reactions),
    batch_size: String(s.batch_size),
    research_cycle_days: String(s.research_cycle_days),
    offer_window_days: String(s.offer_window_days),
    event_lookahead_days: String(s.event_lookahead_days),
    currency: s.currency,
    pipeline_id: s.pipedrive.pipeline_id === undefined ? "" : String(s.pipedrive.pipeline_id),
    stage_id: s.pipedrive.stage_id === undefined ? "" : String(s.pipedrive.stage_id),
    deal_title_suffix: s.pipedrive.deal_title_suffix ?? "",
    research_rules: s.research_rules,
    t_touches: String(s.weekly_targets?.touches ?? 0),
    t_connections: String(s.weekly_targets?.connections ?? 0),
    t_guest_invites: String(s.weekly_targets?.guest_invites ?? 0),
    t_offers: String(s.weekly_targets?.offers ?? 0),
    t_meetings: String(s.weekly_targets?.meetings ?? 0),
  });
  const [fx, setFx] = useState<FxRow[]>(() => Object.entries(s.fx ?? {}).map(([code, rate]) => ({ code, rate: String(rate) })));
  const set = (patch: Partial<typeof v>) => setV((o) => ({ ...o, ...patch }));
  const ro = !canWrite;

  const save = async () => {
    const fxTable: Record<string, number> = {};
    for (const r of fx) {
      const code = r.code.trim().toUpperCase();
      if (code) {
        fxTable[code] = num(r.rate);
      }
    }
    const body: Partial<Settings> = {
      stale_days: num(v.stale_days),
      connect_after_touches: num(v.connect_after_touches),
      connect_after_reactions: num(v.connect_after_reactions),
      batch_size: num(v.batch_size),
      research_cycle_days: num(v.research_cycle_days),
      offer_window_days: num(v.offer_window_days),
      event_lookahead_days: num(v.event_lookahead_days),
      currency: v.currency.trim().toUpperCase(),
      fx: fxTable,
      pipedrive: {
        pipeline_id: optNum(v.pipeline_id),
        stage_id: optNum(v.stage_id),
        deal_title_suffix: v.deal_title_suffix,
      },
      research_rules: v.research_rules,
      weekly_targets: {
        touches: num(v.t_touches),
        connections: num(v.t_connections),
        guest_invites: num(v.t_guest_invites),
        offers: num(v.t_offers),
        meetings: num(v.t_meetings),
      },
    };
    const res = await run(() => salesApi.updateSettings(body));
    if (res.ok) {
      toast({ text: "Settings saved" });
    }
  };

  const numField = (label: string, key: keyof typeof v, min = 0) => (
    <Field label={label}>
      <input type="number" min={min} value={v[key]} readOnly={ro} onChange={(e) => set({ [key]: e.target.value })} />
    </Field>
  );

  return (
    <div className="sales-page sales-narrow">
      <form
        className="sales-form sales-settings"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <h2 className="sales-h2 sales-field-wide">Rhythm</h2>
        {numField("Gone quiet after, days", "stale_days", 1)}
        {numField("Public touches before connecting", "connect_after_touches")}
        {numField("Reactions before connecting", "connect_after_reactions")}
        {numField("Batch size (0 = automatic)", "batch_size")}
        {numField("Research cycle, days", "research_cycle_days", 1)}
        {numField("Offer window, days", "offer_window_days", 1)}
        {numField("Event lookahead, days", "event_lookahead_days", 1)}

        <h2 className="sales-h2 sales-field-wide">Weekly targets</h2>
        {numField("Touches", "t_touches")}
        {numField("Connections", "t_connections")}
        {numField("Guest invitations", "t_guest_invites")}
        {numField("Offers", "t_offers")}
        {numField("Meetings", "t_meetings")}

        <h2 className="sales-h2 sales-field-wide">Money</h2>
        <Field label="Report currency">
          <input value={v.currency} maxLength={3} readOnly={ro} onChange={(e) => set({ currency: e.target.value })} />
        </Field>
        <div className="sales-field sales-field-wide">
          <span className="sales-field-label">FX: units of {v.currency || "the report currency"} per unit of</span>
          <div className="sales-fx">
            {fx.map((r, i) => (
              <div key={i} className="sales-fx-row">
                <input
                  aria-label="Currency"
                  value={r.code}
                  maxLength={3}
                  readOnly={ro}
                  onChange={(e) => setFx((rows) => rows.map((x, j) => (j === i ? { ...x, code: e.target.value } : x)))}
                />
                <input
                  aria-label="Rate"
                  type="number"
                  step="any"
                  value={r.rate}
                  readOnly={ro}
                  onChange={(e) => setFx((rows) => rows.map((x, j) => (j === i ? { ...x, rate: e.target.value } : x)))}
                />
                {canWrite && (
                  <button
                    type="button"
                    className="sales-icon-btn"
                    aria-label={`Remove ${r.code || "rate"}`}
                    onClick={() => setFx((rows) => rows.filter((_, j) => j !== i))}
                  >
                    ×
                  </button>
                )}
              </div>
            ))}
            {canWrite && (
              <button type="button" className="btn sales-btn-sm" onClick={() => setFx((rows) => [...rows, { code: "", rate: "" }])}>
                Add rate
              </button>
            )}
          </div>
        </div>

        <h2 className="sales-h2 sales-field-wide">Pipedrive</h2>
        {numField("Pipeline id", "pipeline_id")}
        {numField("Stage id", "stage_id")}
        <Field label="Deal title suffix" wide>
          <input value={v.deal_title_suffix} readOnly={ro} onChange={(e) => set({ deal_title_suffix: e.target.value })} />
        </Field>

        <h2 className="sales-h2 sales-field-wide">Research rules</h2>
        <Field label="What the agent looks for and how" wide>
          <textarea rows={12} className="sales-mono" value={v.research_rules} readOnly={ro} onChange={(e) => set({ research_rules: e.target.value })} />
        </Field>

        {canWrite && (
          <div className="sales-form-actions sales-field-wide">
            <AsyncButton className="btn btn-primary" onClick={save} pendingText="Saving…">
              Save settings
            </AsyncButton>
          </div>
        )}
      </form>
    </div>
  );
}
