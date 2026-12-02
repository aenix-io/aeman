import { useEffect, useState } from "react";

import type { AccessPolicySpec } from "../api/resources";
import { teamColor } from "../avatar";
import { enabling, levelOf, loginsOf, RESOURCES, roleInUse, rulesOf, withoutRole, type Level } from "../accessform";
import type { Provider } from "../providers/types";

/** AccessModal manages the board's access policy (docs/design/access.md):
 *  who may sign in, the admins, each team's visibility and members, and the
 *  board's own roles. It edits a draft and saves it whole; the server
 *  validates it and every open board re-lists under the result. */
export function AccessModal({
  provider,
  me,
  onSaved,
  onClose,
  initial = null,
}: {
  provider: Pick<Provider, "getAccess" | "setAccess">;
  me: string | null;
  onSaved: () => void;
  onClose: () => void;
  /** A policy already in hand; the dialog asks the server otherwise. */
  initial?: AccessPolicySpec | null;
}) {
  const [spec, setSpec] = useState<AccessPolicySpec | null>(initial);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [newRole, setNewRole] = useState("");
  const [adding, setAdding] = useState<Record<string, string>>({});

  useEffect(() => {
    if (initial) {
      return;
    }
    let cancelled = false;
    provider
      .getAccess()
      .then((p) => !cancelled && setSpec(p.spec))
      .catch((err: unknown) => !cancelled && setError(err instanceof Error ? err.message : String(err)));
    return () => {
      cancelled = true;
    };
  }, [provider, initial]);

  const save = () => {
    if (!spec) {
      return;
    }
    setSaving(true);
    setError(null);
    provider
      .setAccess({ ...spec, roles: spec.roles.filter((r) => !r.builtin) })
      .then((p) => {
        setSpec(p.spec);
        onSaved();
        onClose();
      })
      .catch((err: unknown) => setError(err instanceof Error ? err.message : String(err)))
      .finally(() => setSaving(false));
  };

  const roleNames = spec?.roles.map((r) => r.name) ?? [];
  const setTeam = (team: string, patch: Partial<AccessPolicySpec["teams"][number]>) =>
    setSpec((s) => s && { ...s, teams: s.teams.map((t) => (t.team === team ? { ...t, ...patch } : t)) });
  const setRoleLevel = (name: string, resource: (typeof RESOURCES)[number]["key"], level: Level) =>
    setSpec(
      (s) =>
        s && {
          ...s,
          roles: s.roles.map((r) => {
            if (r.name !== name) {
              return r;
            }
            const levels = Object.fromEntries(RESOURCES.map(({ key }) => [key, levelOf(r.rules, key)])) as Record<
              (typeof RESOURCES)[number]["key"],
              Level
            >;
            levels[resource] = level;
            return { ...r, rules: rulesOf(levels) };
          }),
        },
    );

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal access-modal" role="dialog" aria-modal="true" onClick={(e) => e.stopPropagation()}>
        <div className="modal-header">
          <h2 className="modal-title">Access</h2>
          <button type="button" className="modal-close" onClick={onClose} aria-label="Close">
            ✕
          </button>
        </div>

        <div className="modal-body">
          {!spec && !error && <p className="access-note">Loading…</p>}
          {spec && (
            <>
              <label className="access-toggle">
                <input
                  type="checkbox"
                  checked={spec.enabled}
                  onChange={(e) => setSpec(e.target.checked ? enabling(spec, me) : { ...spec, enabled: false })}
                />
                Control who sees and edits what on this board
              </label>

              {spec.enabled && (
                <>
                  <h3 className="access-heading">Sign-in</h3>
                  <label className="access-toggle">
                    <input
                      type="checkbox"
                      checked={spec.signIn.restricted}
                      onChange={(e) => setSpec({ ...spec, signIn: { ...spec.signIn, restricted: e.target.checked } })}
                    />
                    Only the people listed, the admins and the teams' members
                  </label>
                  {spec.signIn.restricted && (
                    <textarea
                      className="modal-textarea access-logins"
                      placeholder="Logins, one per line"
                      defaultValue={spec.signIn.logins.join("\n")}
                      onBlur={(e) => setSpec({ ...spec, signIn: { ...spec.signIn, logins: loginsOf(e.target.value) } })}
                    />
                  )}

                  <h3 className="access-heading">Admins</h3>
                  <input
                    type="text"
                    className="add-card-input"
                    placeholder="Logins"
                    defaultValue={spec.admins.join(", ")}
                    onBlur={(e) => setSpec({ ...spec, admins: loginsOf(e.target.value) })}
                  />

                  <h3 className="access-heading">Teams</h3>
                  <ul className="teams-manage-list">
                    {spec.teams.map((t) => (
                      <li key={t.team} className="access-team">
                        <div className="teams-manage-row">
                          <span className="team-dot" style={{ background: teamColor(t.team) }} />
                          <span className="access-team-name">{t.team || "No team"}</span>
                          <select
                            value={t.visibility}
                            onChange={(e) => setTeam(t.team, { visibility: e.target.value })}
                            aria-label={`Visibility of ${t.team || "no team"}`}
                          >
                            <option value="public">Public</option>
                            <option value="private">Private</option>
                          </select>
                        </div>
                        {t.members.map((m) => (
                          <div key={m.login} className="teams-manage-row access-member">
                            <span className="access-login">{m.login}</span>
                            <select
                              value={m.role}
                              onChange={(e) =>
                                setTeam(t.team, {
                                  members: t.members.map((x) => (x.login === m.login ? { ...x, role: e.target.value } : x)),
                                })
                              }
                              aria-label={`Role of ${m.login}`}
                            >
                              {roleNames.map((r) => (
                                <option key={r} value={r}>
                                  {r}
                                </option>
                              ))}
                            </select>
                            <button
                              type="button"
                              className="modal-close"
                              aria-label={`Remove ${m.login}`}
                              onClick={() => setTeam(t.team, { members: t.members.filter((x) => x.login !== m.login) })}
                            >
                              ✕
                            </button>
                          </div>
                        ))}
                        <div className="teams-manage-row access-member">
                          <input
                            type="text"
                            className="add-card-input"
                            placeholder="Add a member…"
                            value={adding[t.team] ?? ""}
                            onChange={(e) => setAdding({ ...adding, [t.team]: e.target.value })}
                            onKeyDown={(e) => {
                              if (e.key !== "Enter") {
                                return;
                              }
                              const add = loginsOf(adding[t.team] ?? "").filter(
                                (l) => !t.members.some((m) => m.login === l),
                              );
                              setTeam(t.team, { members: [...t.members, ...add.map((login) => ({ login, role: "editor" }))] });
                              setAdding({ ...adding, [t.team]: "" });
                            }}
                          />
                        </div>
                      </li>
                    ))}
                  </ul>

                  <h3 className="access-heading">Roles</h3>
                  <table className="access-roles">
                    <thead>
                      <tr>
                        <th />
                        {RESOURCES.map((r) => (
                          <th key={r.key}>{r.label}</th>
                        ))}
                        <th />
                      </tr>
                    </thead>
                    <tbody>
                      {spec.roles.map((role) => (
                        <tr key={role.name}>
                          <td>{role.name}</td>
                          {RESOURCES.map(({ key }) => (
                            <td key={key}>
                              <select
                                value={levelOf(role.rules, key)}
                                disabled={role.builtin}
                                onChange={(e) => setRoleLevel(role.name, key, e.target.value as Level)}
                                aria-label={`${role.name}: ${key}`}
                              >
                                <option value="none">—</option>
                                <option value="view">View</option>
                                <option value="edit">Edit</option>
                              </select>
                            </td>
                          ))}
                          <td>
                            {!role.builtin && (
                              <button
                                type="button"
                                className="modal-close"
                                aria-label={`Delete the role ${role.name}`}
                                disabled={roleInUse(spec, role.name) !== null}
                                title={roleInUse(spec, role.name) ?? `Delete the role ${role.name}`}
                                onClick={() => setSpec(withoutRole(spec, role.name))}
                              >
                                ✕
                              </button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  <div className="teams-manage-add">
                    <input
                      type="text"
                      className="add-card-input"
                      placeholder="New role name…"
                      value={newRole}
                      onChange={(e) => setNewRole(e.target.value)}
                    />
                    <button
                      type="button"
                      className="btn"
                      disabled={!newRole.trim() || roleNames.includes(newRole.trim())}
                      onClick={() => {
                        setSpec({ ...spec, roles: [...spec.roles, { name: newRole.trim(), rules: [] }] });
                        setNewRole("");
                      }}
                    >
                      Add
                    </button>
                  </div>
                </>
              )}
            </>
          )}
          {error && (
            <p className="form-error" role="alert">
              {error}
            </p>
          )}
        </div>

        <div className="modal-footer">
          <button type="button" className="btn" onClick={onClose}>
            Cancel
          </button>
          <button type="button" className="btn btn-primary" onClick={save} disabled={!spec || saving}>
            Save
          </button>
        </div>
      </div>
    </div>
  );
}
