// The access dialog's edits to a policy spec (components/AccessModal.tsx).
// Nothing here decides a right: the server validates the policy it is sent
// and answers what it stored. These are the dialog's own small steps —
// reading a list of logins, a role's level per board, turning the policy on.
import type { AccessPolicySpec } from "./api/resources";
import type { Resource } from "./access";

export type Level = "none" | "view" | "edit";

export const RESOURCES: { key: Resource; label: string }[] = [
  { key: "team", label: "Team" },
  { key: "backlog", label: "Backlog" },
  { key: "strategy", label: "Strategy" },
];

/** loginsOf reads logins typed one per line, by commas or by spaces, each
 *  once, an @ in front dropped. */
export function loginsOf(text: string): string[] {
  const out: string[] = [];
  for (const raw of text.split(/[\s,]+/)) {
    const l = raw.replace(/^@/, "").trim();
    if (l && !out.includes(l)) {
      out.push(l);
    }
  }
  return out;
}

type Rule = AccessPolicySpec["roles"][number]["rules"][number];

/** levelOf is what a role's rules give on one board: edit, view or none. */
export function levelOf(rules: readonly Rule[], r: Resource): Level {
  let level: Level = "none";
  for (const rule of rules) {
    if (!rule.resources.includes(r) && !rule.resources.includes("*")) {
      continue;
    }
    if (rule.verbs.includes("edit") || rule.verbs.includes("*")) {
      return "edit";
    }
    if (rule.verbs.includes("view")) {
      level = "view";
    }
  }
  return level;
}

/** rulesOf writes a level per board back as rules, one per level. */
export function rulesOf(levels: Record<Resource, Level>): Rule[] {
  const rules: Rule[] = [];
  for (const level of ["view", "edit"] as const) {
    const resources = RESOURCES.map((r) => r.key).filter((k) => levels[k] === level);
    if (resources.length > 0) {
      rules.push({ resources, verbs: level === "edit" ? ["view", "edit"] : ["view"] });
    }
  }
  return rules;
}

/** enabling turns a policy on with the person doing it among the admins, so
 *  the first save does not lock them out (the server refuses that). */
export function enabling(spec: AccessPolicySpec, me: string | null): AccessPolicySpec {
  const admins = me && !spec.admins.includes(me) ? [...spec.admins, me] : spec.admins;
  return { ...spec, enabled: true, admins };
}
