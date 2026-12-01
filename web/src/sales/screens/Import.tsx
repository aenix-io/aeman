// Import: an Apollo people or company export, previewed as a dry run, then
// applied.

import { useState } from "react";

import { salesApi } from "../api";
import { AsyncButton, Chip, Empty, Field } from "../components";
import { Link, useSales } from "../context";
import { SEGMENTS, segmentLabel } from "../kinds";
import { routeHref } from "../routes";
import type { ImportResult, Segment } from "../types";

function ResultTable({ result }: { result: ImportResult }) {
  return (
    <div className="sales-table-wrap">
      <table className="sales-table sales-table-compact">
        <thead>
          <tr>
            <th scope="col">Action</th>
            <th scope="col">Kind</th>
            <th scope="col">Name</th>
            <th scope="col">Company</th>
            <th scope="col">Changes or reason</th>
          </tr>
        </thead>
        <tbody>
          {result.rows.map((r, i) => {
            const warn = r.action !== "skip" && !!r.reason;
            return (
              <tr key={i} className={warn ? "sales-row-warn" : r.action === "skip" ? "sales-row-dim" : undefined}>
                <td>{r.action}</td>
                <td>{r.kind}</td>
                <td className="sales-strong">{r.name}</td>
                <td>{r.company ?? ""}</td>
                <td>
                  {r.changes && r.changes.length > 0 && <span>{r.changes.join(", ")}</span>}
                  {r.reason && <span className={warn ? "sales-warn-text" : "sales-muted"}>{r.changes?.length ? " · " : ""}{r.reason}</span>}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function Counts({ result }: { result: ImportResult }) {
  return (
    <div className="sales-import-counts">
      <Chip>{result.format === "people" ? "People export" : "Company export"}</Chip>
      <span>
        New: <strong>{result.created.companies}</strong> companies, <strong>{result.created.people}</strong> people
      </span>
      <span>
        Updated: <strong>{result.updated.companies}</strong> companies, <strong>{result.updated.people}</strong> people
      </span>
      <span>
        Skipped: <strong>{result.skipped}</strong>
      </span>
    </div>
  );
}

export function ImportScreen() {
  const { canWrite, run } = useSales();
  const [segment, setSegment] = useState<Segment>("dream100");
  const [tier, setTier] = useState(2);
  const [csv, setCsv] = useState("");
  const [fileName, setFileName] = useState("");
  const [preview, setPreview] = useState<ImportResult | null>(null);
  const [done, setDone] = useState<ImportResult | null>(null);

  if (!canWrite) {
    return (
      <div className="sales-page">
        <Empty>This account can read the sales list but not change it.</Empty>
      </div>
    );
  }

  const reset = () => {
    setPreview(null);
    setDone(null);
  };
  const go = async (dryRun: boolean) => {
    const res = await run(() => salesApi.importCsv({ csv, segment, tier, dry_run: dryRun }));
    if (res.ok) {
      if (dryRun) {
        setPreview(res.value);
        setDone(null);
      } else {
        setDone(res.value);
        setPreview(null);
      }
    }
  };

  return (
    <div className="sales-page sales-narrow">
      <div className="sales-form sales-import-form">
        <Field label="Segment">
          <select
            value={segment}
            onChange={(e) => {
              setSegment(e.target.value as Segment);
              reset();
            }}
          >
            {SEGMENTS.map((s) => (
              <option key={s} value={s}>
                {segmentLabel(s)}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Tier">
          <select
            value={tier}
            onChange={(e) => {
              setTier(Number(e.target.value));
              reset();
            }}
          >
            {[1, 2, 3].map((t) => (
              <option key={t} value={t}>
                Tier {t}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Apollo CSV export" wide>
          <input
            type="file"
            accept=".csv,text/csv"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (!f) {
                return;
              }
              setFileName(f.name);
              void f.text().then((t) => {
                setCsv(t);
                reset();
              });
            }}
          />
        </Field>
        <Field label={fileName ? `Contents of ${fileName}` : "Or paste the CSV"} wide>
          <textarea
            rows={8}
            className="sales-mono"
            value={csv}
            onChange={(e) => {
              setCsv(e.target.value);
              setFileName("");
              reset();
            }}
          />
        </Field>
        <div className="sales-form-actions sales-field-wide">
          <AsyncButton className="btn" disabled={!csv.trim()} onClick={() => go(true)} pendingText="Checking…">
            Preview
          </AsyncButton>
          <AsyncButton className="btn btn-primary" disabled={!preview} onClick={() => go(false)} pendingText="Importing…">
            Import
          </AsyncButton>
        </div>
      </div>

      {preview && (
        <section className="sales-section" aria-label="Preview">
          <h2 className="sales-h2">Preview</h2>
          <Counts result={preview} />
          <ResultTable result={preview} />
        </section>
      )}
      {done && (
        <section className="sales-section" aria-label="Imported">
          <h2 className="sales-h2">Imported</h2>
          <Counts result={done} />
          <p>
            <Link href={routeHref({ view: "companies", query: {} })}>Open Companies</Link>
          </p>
          <ResultTable result={done} />
        </section>
      )}
    </div>
  );
}
