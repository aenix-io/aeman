import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import type { AccessPolicySpec } from "../api/resources";
import { AccessModal } from "./AccessModal";

// The Access dialog (docs/design/access.md): the board's own roles can be
// deleted from it, and one still given to somebody cannot — the button is
// there, shut, and says who has it; the built-in roles have none.

const spec: AccessPolicySpec = {
  enabled: true,
  signIn: { restricted: false, logins: [] },
  admins: ["root"],
  roles: [
    { name: "viewer", builtin: true, rules: [{ resources: ["*"], verbs: ["view"] }] },
    { name: "editor", builtin: true, rules: [{ resources: ["*"], verbs: ["view", "edit"] }] },
    { name: "planner", rules: [{ resources: ["strategy"], verbs: ["view", "edit"] }] },
    { name: "unused", rules: [] },
  ],
  teams: [{ team: "ops", visibility: "private", members: [{ login: "op", role: "planner" }] }],
};

const draw = () =>
  renderToStaticMarkup(
    <AccessModal provider={{ getAccess: vi.fn(), setAccess: vi.fn() }} me="root" onSaved={vi.fn()} onClose={vi.fn()} initial={spec} />,
  );

const button = (html: string, label: string) => html.match(new RegExp(`<button[^>]*aria-label="${label}"[^>]*>`))?.[0] ?? "";

describe("the Access dialog's roles", () => {
  it("offers to delete a role nobody uses", () => {
    const b = button(draw(), "Delete the role unused");
    expect(b).not.toBe("");
    expect(b).not.toContain("disabled");
  });

  it("shuts the delete of a role in use and says who has it", () => {
    const b = button(draw(), "Delete the role planner");
    expect(b).toContain('disabled=""');
    expect(b).toContain("Still given to op in ops: change their role first");
  });

  it("offers no delete on a built-in role", () => {
    const html = draw();
    expect(button(html, "Delete the role viewer")).toBe("");
    expect(button(html, "Delete the role editor")).toBe("");
  });
});
