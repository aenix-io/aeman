// The dialogs that create and edit records: company, person, signal, event,
// "left the company", and the hand-over to Pipedrive.

import { useMemo, useState, type FormEvent, type ReactNode } from "react";

import { salesApi } from "./api";
import { AsyncButton, Dialog, ExternalLink, Field, StageChip } from "./components";
import { useSales } from "./context";
import { dealUrl } from "./routes";
import {
  APPEARANCE_FORMATS,
  ROLES,
  SEGMENTS,
  SIGNAL_CATEGORIES,
  categoryLabel,
  roleLabel,
  segmentLabel,
} from "./kinds";
import type {
  Company,
  CompanyInput,
  EventInput,
  Person,
  PersonInput,
  PushResult,
  Role,
  SalesEvent,
  Segment,
  Signal,
  SignalCategory,
  SignalInput,
} from "./types";

function FormDialog({
  title,
  submitLabel,
  onClose,
  onSubmit,
  children,
  wide,
}: {
  title: string;
  submitLabel: string;
  onClose: () => void;
  onSubmit: () => Promise<boolean>;
  children: ReactNode;
  wide?: boolean;
}) {
  const submit = async () => {
    if (await onSubmit()) {
      onClose();
    }
  };
  const onForm = (e: FormEvent) => {
    e.preventDefault();
    void submit();
  };
  return (
    <Dialog
      title={title}
      onClose={onClose}
      wide={wide}
      footer={
        <>
          <button type="button" className="btn" onClick={onClose}>
            Cancel
          </button>
          <AsyncButton className="btn btn-primary" onClick={submit}>
            {submitLabel}
          </AsyncButton>
        </>
      }
    >
      <form className="sales-form" onSubmit={onForm}>
        {children}
        <button type="submit" hidden />
      </form>
    </Dialog>
  );
}

function owners(companies: Iterable<Company>, me: string): string[] {
  const set = new Set<string>([me]);
  for (const c of companies) {
    if (c.owner) {
      set.add(c.owner);
    }
  }
  return [...set].filter(Boolean).sort();
}

export function CompanyForm({ company, onClose }: { company?: Company; onClose: () => void }) {
  const { run, state, navigate } = useSales();
  const [v, setV] = useState<CompanyInput>({
    name: company?.name ?? "",
    domain: company?.domain ?? "",
    linkedin: company?.linkedin ?? "",
    segment: company?.segment ?? "dream100",
    tier: company?.tier ?? 2,
    owner: company?.owner ?? state.me,
    notes: company?.notes ?? "",
  });
  const set = (patch: Partial<CompanyInput>) => setV((o) => ({ ...o, ...patch }));
  const ownerList = owners(state.companies, state.me);
  const submit = async () => {
    if (company) {
      return (await run(() => salesApi.updateCompany(company.id, v))).ok;
    }
    const res = await run(() => salesApi.createCompany(v));
    const id = res.ok ? (res.value as { id?: string } | undefined)?.id : undefined;
    if (id) {
      navigate(`/sales/companies/${encodeURIComponent(id)}`);
    }
    return res.ok;
  };
  return (
    <FormDialog title={company ? `Edit ${company.name}` : "Add company"} submitLabel={company ? "Save" : "Add"} onClose={onClose} onSubmit={submit}>
      <Field label="Name">
        <input data-autofocus required value={v.name} onChange={(e) => set({ name: e.target.value })} />
      </Field>
      <Field label="Domain">
        <input value={v.domain} placeholder="example.com" onChange={(e) => set({ domain: e.target.value })} />
      </Field>
      <Field label="LinkedIn" wide>
        <input value={v.linkedin} placeholder="linkedin.com/company/…" onChange={(e) => set({ linkedin: e.target.value })} />
      </Field>
      <Field label="Segment">
        <select value={v.segment} onChange={(e) => set({ segment: e.target.value as Segment })}>
          {SEGMENTS.map((s) => (
            <option key={s} value={s}>
              {segmentLabel(s)}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Tier">
        <select value={v.tier} onChange={(e) => set({ tier: Number(e.target.value) })}>
          {[1, 2, 3].map((t) => (
            <option key={t} value={t}>
              Tier {t}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Owner">
        <input list="sales-owners" value={v.owner} onChange={(e) => set({ owner: e.target.value })} />
        <datalist id="sales-owners">
          {ownerList.map((o) => (
            <option key={o} value={o} />
          ))}
        </datalist>
      </Field>
      <Field label="Notes" wide>
        <textarea rows={3} value={v.notes} onChange={(e) => set({ notes: e.target.value })} />
      </Field>
    </FormDialog>
  );
}

export function PersonForm({ person, companyId, onClose }: { person?: Person; companyId?: string; onClose: () => void }) {
  const { run, state, navigate } = useSales();
  const [v, setV] = useState<PersonInput>({
    name: person?.name ?? "",
    title: person?.title ?? "",
    company_id: person ? (person.company_id ?? "") : (companyId ?? ""),
    employer: person?.employer ?? "",
    role: person?.role ?? "",
    linkedin: person?.linkedin ?? "",
    email: person?.email ?? "",
    location: person?.location ?? "",
    owner: person?.owner ?? state.me,
    notes: person?.notes ?? "",
  });
  const set = (patch: Partial<PersonInput>) => setV((o) => ({ ...o, ...patch }));
  const companies = useMemo(() => [...state.companies].sort((a, b) => a.name.localeCompare(b.name)), [state.companies]);
  const submit = async () => {
    const body: PersonInput = { ...v, employer: v.company_id ? "" : v.employer };
    if (person) {
      return (await run(() => salesApi.updatePerson(person.id, body))).ok;
    }
    const res = await run(() => salesApi.createPerson(body));
    const id = res.ok ? (res.value as { id?: string } | undefined)?.id : undefined;
    if (id && !companyId) {
      navigate(`/sales/people/${encodeURIComponent(id)}`);
    }
    return res.ok;
  };
  return (
    <FormDialog title={person ? `Edit ${person.name}` : "Add person"} submitLabel={person ? "Save" : "Add"} onClose={onClose} onSubmit={submit}>
      <Field label="Name">
        <input data-autofocus required value={v.name} onChange={(e) => set({ name: e.target.value })} />
      </Field>
      <Field label="Title">
        <input value={v.title} onChange={(e) => set({ title: e.target.value })} />
      </Field>
      <Field label="Company">
        <select value={v.company_id} onChange={(e) => set({ company_id: e.target.value })}>
          <option value="">Not tracked</option>
          {companies.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </select>
      </Field>
      {!v.company_id && (
        <Field label="Employer">
          <input value={v.employer} onChange={(e) => set({ employer: e.target.value })} />
        </Field>
      )}
      <Field label="Role">
        <select value={v.role} onChange={(e) => set({ role: e.target.value as Role | "" })}>
          <option value="">—</option>
          {ROLES.map((r) => (
            <option key={r} value={r}>
              {roleLabel(r)}
            </option>
          ))}
        </select>
      </Field>
      <Field label="LinkedIn">
        <input value={v.linkedin} placeholder="linkedin.com/in/…" onChange={(e) => set({ linkedin: e.target.value })} />
      </Field>
      <Field label="Email">
        <input type="email" value={v.email} onChange={(e) => set({ email: e.target.value })} />
      </Field>
      <Field label="Location">
        <input value={v.location} onChange={(e) => set({ location: e.target.value })} />
      </Field>
      <Field label="Owner">
        <input value={v.owner} onChange={(e) => set({ owner: e.target.value })} />
      </Field>
      <Field label="Notes" wide>
        <textarea rows={3} value={v.notes} onChange={(e) => set({ notes: e.target.value })} />
      </Field>
    </FormDialog>
  );
}

export function SignalForm({
  signal,
  companyId,
  onClose,
}: {
  signal?: Signal;
  companyId?: string;
  onClose: () => void;
}) {
  const { run, state, today } = useSales();
  const [v, setV] = useState<SignalInput>({
    company_id: signal?.company_id ?? companyId ?? state.companies[0]?.id ?? "",
    person_id: signal?.person_id ?? "",
    person_name: signal?.person_name ?? "",
    category: signal?.category ?? "news",
    format: signal?.format ?? "",
    venue: signal?.venue ?? "",
    title: signal?.title ?? "",
    url: signal?.url ?? "",
    summary: signal?.summary ?? "",
    relevance: signal?.relevance ?? 2,
    at: signal?.at ?? today,
  });
  const set = (patch: Partial<SignalInput>) => setV((o) => ({ ...o, ...patch }));
  const companies = useMemo(() => [...state.companies].sort((a, b) => a.name.localeCompare(b.name)), [state.companies]);
  const people = state.people.filter((p) => p.company_id === v.company_id && !p.alumni);
  const appearance = v.category === "appearance";
  const submit = async () => {
    const body: SignalInput = {
      ...v,
      person_id: v.person_id || undefined,
      person_name: v.person_id ? undefined : v.person_name || undefined,
      format: appearance ? v.format || undefined : undefined,
      venue: appearance ? v.venue || undefined : undefined,
    };
    return (await run(() => (signal ? salesApi.updateSignal(signal.id, body) : salesApi.createSignal(body)))).ok;
  };
  return (
    <FormDialog title={signal ? "Edit signal" : "Add signal"} submitLabel={signal ? "Save" : "Add"} onClose={onClose} onSubmit={submit} wide>
      <Field label="Company">
        <select value={v.company_id} onChange={(e) => set({ company_id: e.target.value, person_id: "" })} required>
          {companies.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Date">
        <input type="date" value={v.at} onChange={(e) => set({ at: e.target.value })} />
      </Field>
      <Field label="Person">
        <select value={v.person_id} onChange={(e) => set({ person_id: e.target.value })}>
          <option value="">Not tracked / none</option>
          {people.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
      </Field>
      {!v.person_id && (
        <Field label="Person name">
          <input value={v.person_name} onChange={(e) => set({ person_name: e.target.value })} />
        </Field>
      )}
      <Field label="Category">
        <select value={v.category} onChange={(e) => set({ category: e.target.value as SignalCategory })}>
          {SIGNAL_CATEGORIES.map((c) => (
            <option key={c} value={c}>
              {categoryLabel(c)}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Relevance">
        <select value={v.relevance} onChange={(e) => set({ relevance: Number(e.target.value) })}>
          <option value={1}>1 · low</option>
          <option value={2}>2 · medium</option>
          <option value={3}>3 · high</option>
        </select>
      </Field>
      {appearance && (
        <>
          <Field label="Format">
            <select value={v.format} onChange={(e) => set({ format: e.target.value })}>
              <option value="">—</option>
              {APPEARANCE_FORMATS.map((f) => (
                <option key={f} value={f}>
                  {f}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Venue">
            <input value={v.venue} onChange={(e) => set({ venue: e.target.value })} />
          </Field>
        </>
      )}
      <Field label="Title" wide>
        <input data-autofocus required value={v.title} onChange={(e) => set({ title: e.target.value })} />
      </Field>
      <Field label="URL" wide>
        <input type="url" value={v.url} onChange={(e) => set({ url: e.target.value })} />
      </Field>
      <Field label="Summary" wide>
        <textarea rows={3} value={v.summary} onChange={(e) => set({ summary: e.target.value })} />
      </Field>
    </FormDialog>
  );
}

export function EventForm({ event, onClose }: { event?: SalesEvent; onClose: () => void }) {
  const { run } = useSales();
  const [v, setV] = useState({
    name: event?.name ?? "",
    date: event?.date ?? "",
    end_date: event?.end_date ?? "",
    location: event?.location ?? "",
    url: event?.url ?? "",
    topics: (event?.topics ?? []).join(", "),
    notes: event?.notes ?? "",
  });
  const set = (patch: Partial<typeof v>) => setV((o) => ({ ...o, ...patch }));
  const submit = async () => {
    const body: EventInput = {
      name: v.name,
      date: v.date,
      end_date: v.end_date || undefined,
      location: v.location,
      url: v.url,
      topics: v.topics
        .split(",")
        .map((t) => t.trim())
        .filter(Boolean),
      notes: v.notes,
    };
    return (await run(() => (event ? salesApi.updateEvent(event.id, body) : salesApi.createEvent(body)))).ok;
  };
  return (
    <FormDialog title={event ? `Edit ${event.name}` : "Add event"} submitLabel={event ? "Save" : "Add"} onClose={onClose} onSubmit={submit}>
      <Field label="Name" wide>
        <input data-autofocus required value={v.name} onChange={(e) => set({ name: e.target.value })} />
      </Field>
      <Field label="Starts">
        <input type="date" required value={v.date} onChange={(e) => set({ date: e.target.value })} />
      </Field>
      <Field label="Ends">
        <input type="date" value={v.end_date} onChange={(e) => set({ end_date: e.target.value })} />
      </Field>
      <Field label="Location">
        <input value={v.location} onChange={(e) => set({ location: e.target.value })} />
      </Field>
      <Field label="URL">
        <input type="url" value={v.url} onChange={(e) => set({ url: e.target.value })} />
      </Field>
      <Field label="Topics" wide>
        <input value={v.topics} placeholder="Comma-separated" onChange={(e) => set({ topics: e.target.value })} />
      </Field>
      <Field label="Notes" wide>
        <textarea rows={3} value={v.notes} onChange={(e) => set({ notes: e.target.value })} />
      </Field>
    </FormDialog>
  );
}

type MoveChoice = "tracked" | "other" | "left";

export function MoveForm({ person, onClose }: { person: Person; onClose: () => void }) {
  const { run, state } = useSales();
  const [choice, setChoice] = useState<MoveChoice>("tracked");
  const others = useMemo(
    () => state.companies.filter((c) => c.id !== person.company_id).sort((a, b) => a.name.localeCompare(b.name)),
    [state.companies, person.company_id],
  );
  const [companyId, setCompanyId] = useState(others[0]?.id ?? "");
  const [employer, setEmployer] = useState("");
  const [title, setTitle] = useState("");
  const submit = async () => {
    const body =
      choice === "tracked"
        ? { company_id: companyId, title: title || undefined }
        : choice === "other"
          ? { employer, title: title || undefined }
          : {};
    return (await run(() => salesApi.movePerson(person.id, body))).ok;
  };
  return (
    <FormDialog title={`${person.name} left the company`} submitLabel="Save" onClose={onClose} onSubmit={submit}>
      <fieldset className="sales-radios sales-field-wide">
        <legend className="sales-field-label">Where to</legend>
        <label>
          <input type="radio" name="move" checked={choice === "tracked"} onChange={() => setChoice("tracked")} data-autofocus />
          A tracked company
        </label>
        <label>
          <input type="radio" name="move" checked={choice === "other"} onChange={() => setChoice("other")} />
          Another employer
        </label>
        <label>
          <input type="radio" name="move" checked={choice === "left"} onChange={() => setChoice("left")} />
          Just left
        </label>
      </fieldset>
      {choice === "tracked" && (
        <Field label="Company">
          <select value={companyId} onChange={(e) => setCompanyId(e.target.value)}>
            {others.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      {choice === "other" && (
        <Field label="Employer">
          <input required value={employer} onChange={(e) => setEmployer(e.target.value)} />
        </Field>
      )}
      {choice !== "left" && (
        <Field label="New title">
          <input value={title} onChange={(e) => setTitle(e.target.value)} />
        </Field>
      )}
    </FormDialog>
  );
}

export function PushForm({ company, onClose }: { company: Company; onClose: () => void }) {
  const { run, state } = useSales();
  const people = state.people.filter((p) => p.company_id === company.id && !p.alumni);
  const [picked, setPicked] = useState<Set<string>>(
    () => new Set(people.filter((p) => p.stage === "replied" || p.stage === "commercial").map((p) => p.id)),
  );
  const [result, setResult] = useState<PushResult | null>(null);
  const toggle = (id: string) =>
    setPicked((s) => {
      const n = new Set(s);
      if (n.has(id)) {
        n.delete(id);
      } else {
        n.add(id);
      }
      return n;
    });
  const push = async () => {
    const res = await run(() => salesApi.push(company.id, { person_ids: [...picked] }));
    if (res.ok) {
      setResult(res.value);
    }
  };
  if (result) {
    const url = result.deal_url ?? dealUrl(state.pipedrive.url, result.deal_id);
    return (
      <Dialog
        title="Pushed to Pipedrive"
        onClose={onClose}
        footer={
          <button type="button" className="btn btn-primary" onClick={onClose}>
            Done
          </button>
        }
      >
        <p>
          {company.name} is now a deal in Pipedrive.{" "}
          {url && <ExternalLink href={url}>Open the deal</ExternalLink>}
        </p>
      </Dialog>
    );
  }
  return (
    <Dialog
      title={`Push ${company.name} to Pipedrive`}
      onClose={onClose}
      footer={
        <>
          <button type="button" className="btn" onClick={onClose}>
            Cancel
          </button>
          <AsyncButton className="btn btn-primary" onClick={push} pendingText="Pushing…">
            Push
          </AsyncButton>
        </>
      }
    >
      <p className="sales-muted">People to create in Pipedrive with the deal:</p>
      <ul className="sales-checklist">
        {people.map((p) => (
          <li key={p.id}>
            <label>
              <input type="checkbox" checked={picked.has(p.id)} onChange={() => toggle(p.id)} />
              <span>{p.name}</span>
              <span className="sales-muted">{p.title}</span>
              <StageChip stage={p.stage} />
            </label>
          </li>
        ))}
      </ul>
    </Dialog>
  );
}
