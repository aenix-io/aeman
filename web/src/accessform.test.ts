import { describe, expect, it } from "vitest";

import { enabling, levelOf, loginsOf, roleInUse, rulesOf, withoutRole } from "./accessform";

describe("the access dialog's edits", () => {
  it("reads logins however they are typed, each once", () => {
    expect(loginsOf("alice, @bob\ncarol  alice")).toEqual(["alice", "bob", "carol"]);
    expect(loginsOf("  ")).toEqual([]);
  });
  it("reads a role's level per board, edit winning, * naming every one", () => {
    const rules = [
      { resources: ["team"], verbs: ["view"] },
      { resources: ["team", "strategy"], verbs: ["edit"] },
    ];
    expect(levelOf(rules, "team")).toBe("edit");
    expect(levelOf(rules, "backlog")).toBe("none");
    expect(levelOf([{ resources: ["*"], verbs: ["view"] }], "backlog")).toBe("view");
  });
  it("writes levels back as rules that read the same", () => {
    const levels = { team: "edit", backlog: "view", strategy: "none" } as const;
    const rules = rulesOf(levels);
    expect(rules).toEqual([
      { resources: ["backlog"], verbs: ["view"] },
      { resources: ["team"], verbs: ["view", "edit"] },
    ]);
    expect(levelOf(rules, "team")).toBe("edit");
    expect(levelOf(rules, "strategy")).toBe("none");
  });
  it("deletes a role nobody uses, and says who still uses one", () => {
    const spec = {
      enabled: true,
      signIn: { restricted: false, logins: [] },
      admins: ["root"],
      roles: [
        { name: "viewer", builtin: true, rules: [] },
        { name: "planner", rules: [] },
        { name: "unused", rules: [] },
      ],
      teams: [
        { team: "ops", visibility: "private", members: [{ login: "op", role: "planner" }] },
        { team: "", visibility: "public", members: [{ login: "ann", role: "planner" }] },
      ],
    };
    expect(roleInUse(spec, "planner")).toBe("Still given to op in ops, ann in No team: change their role first");
    expect(withoutRole(spec, "planner")).toBe(spec);
    expect(roleInUse(spec, "viewer")).toBe("A built-in role cannot be deleted");
    expect(roleInUse(spec, "unused")).toBeNull();
    expect(withoutRole(spec, "unused").roles.map((r) => r.name)).toEqual(["viewer", "planner"]);
  });

  it("turns a policy on with its author among the admins, once", () => {
    const spec = { enabled: false, signIn: { restricted: false, logins: [] }, admins: ["root"], roles: [], teams: [] };
    expect(enabling(spec, "me").admins).toEqual(["root", "me"]);
    expect(enabling(spec, "root").admins).toEqual(["root"]);
    expect(enabling(spec, null).enabled).toBe(true);
  });
});
