// The sales module's address: /sales/<screen>[/<id>] plus the filters in the
// query string. Pure; SalesApp pushes and pops these through history.

export type View =
  | "today"
  | "map"
  | "progress"
  | "companies"
  | "company"
  | "people"
  | "person"
  | "signals"
  | "alumni"
  | "pipeline"
  | "import"
  | "settings";

export type Tab = Exclude<View, "company" | "person">;

export interface Route {
  view: View;
  id?: string;
  query: Record<string, string>;
}

export const TABS: readonly { tab: Tab; label: string }[] = [
  { tab: "today", label: "Today" },
  { tab: "map", label: "Map" },
  { tab: "progress", label: "Progress" },
  { tab: "companies", label: "Companies" },
  { tab: "people", label: "People" },
  { tab: "signals", label: "Signals" },
  { tab: "alumni", label: "Alumni" },
  { tab: "pipeline", label: "Pipeline" },
  { tab: "import", label: "Import" },
  { tab: "settings", label: "Settings" },
];

const LISTS = new Set<string>(["map", "progress", "companies", "people", "signals", "alumni", "pipeline", "import", "settings"]);

export const SALES_BASE = "/sales";

/** isSalesPath: whether the page address belongs to the sales module. */
export function isSalesPath(pathname: string): boolean {
  return pathname === SALES_BASE || pathname.startsWith(`${SALES_BASE}/`);
}

export function parseRoute(pathname: string, search: string): Route {
  const query: Record<string, string> = {};
  new URLSearchParams(search).forEach((v, k) => {
    query[k] = v;
  });
  const rest = pathname.startsWith(SALES_BASE) ? pathname.slice(SALES_BASE.length) : pathname;
  const parts = rest.split("/").filter(Boolean);
  if (parts.length === 1 && LISTS.has(parts[0])) {
    return { view: parts[0] as View, query };
  }
  if (parts.length === 2 && (parts[0] === "companies" || parts[0] === "people")) {
    let id = parts[1];
    try {
      id = decodeURIComponent(id);
    } catch {
      // keep it raw
    }
    return { view: parts[0] === "companies" ? "company" : "person", id, query };
  }
  return { view: "today", query: parts.length === 0 ? query : {} };
}

export function routeHref(route: Route): string {
  let path = SALES_BASE;
  switch (route.view) {
    case "today":
      break;
    case "company":
      path += `/companies/${encodeURIComponent(route.id ?? "")}`;
      break;
    case "person":
      path += `/people/${encodeURIComponent(route.id ?? "")}`;
      break;
    default:
      path += `/${route.view}`;
  }
  const params = new URLSearchParams();
  for (const [k, v] of Object.entries(route.query)) {
    if (v !== "" && v !== undefined) {
      params.set(k, v);
    }
  }
  const qs = params.toString();
  return qs ? `${path}?${qs}` : path;
}

/** withQuery: the same route with some filters set (non-empty) or cleared (""). */
export function withQuery(route: Route, patch: Record<string, string | undefined>): Route {
  const query = { ...route.query };
  for (const [k, v] of Object.entries(patch)) {
    if (v === undefined || v === "") {
      delete query[k];
    } else {
      query[k] = v;
    }
  }
  return { ...route, query };
}

export function tabOf(view: View): Tab {
  if (view === "company") {
    return "companies";
  }
  if (view === "person") {
    return "people";
  }
  return view;
}

export function companyHref(id: string): string {
  return routeHref({ view: "company", id, query: {} });
}

export function personHref(id: string): string {
  return routeHref({ view: "person", id, query: {} });
}

/** dealUrl: a Pipedrive deal's page under the account's address (state.pipedrive.url). */
export function dealUrl(base: string | undefined, dealId: number | undefined): string | undefined {
  if (!base || !dealId) {
    return undefined;
  }
  return `${base.replace(/\/+$/, "")}/deal/${dealId}`;
}
