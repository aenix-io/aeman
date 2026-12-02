// What the visitor may do (docs/design/access.md). The server decides every
// read, write and watch frame; the board asks GET /access/review once and
// uses this file only to hide the controls the server would refuse. The
// one rule mirrored here is pkg/board's CardResources + CardAllowed — what a
// card IS for access and which grant decides it — run against the case
// table pkg/board/testdata/access_cases.json that both sides share.
import { effectiveTeamOf } from "./ownership";
import type { Card } from "./providers/types";

export type Verb = "view" | "edit";
export type Resource = "team" | "backlog" | "strategy";

/** Review is the part of the server's AccessReview status the board uses. */
export interface Review {
  enabled: boolean;
  admin: boolean;
  manage?: boolean;
  teams: { team: string; visibility?: string; role?: string; verbs: Record<Resource, string[]> }[];
}

/** OPEN_REVIEW is no policy: everything the repositories allow. */
export const OPEN_REVIEW: Review = { enabled: false, admin: false, teams: [] };

/** mayTeam answers a verb on a resource of a team. No policy (or no answer
 *  yet: the server refuses anyway) is everything; an admin everything; a team
 *  the review does not name, nothing. */
export function mayTeam(review: Review | null, team: string, resource: Resource, verb: Verb): boolean {
  if (!review || !review.enabled || review.admin) {
    return true;
  }
  const t = review.teams.find((x) => x.team === team);
  return !!t && t.verbs[resource].includes(verb);
}

type Held = readonly Card[];

const isPlanning = (c: Pick<Card, "type">) => !!c.type;

/** underPlan reports a planning card above the card — through the cards the
 *  board holds, else the server's lineage. */
function underPlan(c: Card, cards: Held): boolean {
  const byId = new Map(cards.map((x) => [x.itemId, x]));
  const seen = new Set([c.itemId]);
  for (let id = c.parent, hops = 0; id && hops < 7; hops++) {
    const p = byId.get(id);
    if (!p) {
      return (c.lineage ?? []).some((l) => !!l.type);
    }
    if (seen.has(p.itemId)) {
      break;
    }
    seen.add(p.itemId);
    if (isPlanning(p)) {
      return true;
    }
    id = p.parent;
  }
  return false;
}

/** cardResources is what a card is for access: a planning card is Strategy;
 *  a task is Team in work and Backlog when parked, and Strategy as well under
 *  a planning card (a review card, under its task's). */
export function cardResources(c: Card, cards: Held): Resource[] {
  if (isPlanning(c)) {
    return ["strategy"];
  }
  const out: Resource[] = [c.parked ? "backlog" : "team"];
  let under = c;
  if (c.reviewOf) {
    under = cards.find((x) => x.itemId === c.reviewOf) ?? c;
  }
  if (isPlanning(under) || underPlan(under, cards)) {
    out.push("strategy");
  }
  return out;
}

/** teamsMay is the teams of a list on which the visitor holds a verb on a
 *  resource — what an add box may offer. */
export function teamsMay(review: Review | null, teams: readonly string[], resource: Resource, verb: Verb): string[] {
  return teams.filter((t) => mayTeam(review, t, resource, verb));
}

/** mayEditAll reports every card editable — a drag or a gesture moving a
 *  group moves all of them or none. */
export function mayEditAll(review: Review | null, cs: readonly Card[], cards: Held): boolean {
  return cs.every((c) => mayCard(review, c, "edit", cards));
}

/** mayTake answers the Backlog's Take: the card is edited where it stands,
 *  and it lands in work on its team's Team view, which must be editable too. */
export function mayTake(review: Review | null, c: Card, cards: Held): boolean {
  return mayCard(review, c, "edit", cards) && mayTeam(review, effectiveTeamOf(c, cards), "team", "edit");
}

/** NOT_YOURS is the reason a refused control gives. */
export const NOT_YOURS = "Your role on this team does not let you change this";

/** mayCard answers a verb on a card: any of its resources granting the verb
 *  in the team it counts under. */
export function mayCard(review: Review | null, c: Card, verb: Verb, cards: Held): boolean {
  if (!review || !review.enabled || review.admin) {
    return true;
  }
  const team = effectiveTeamOf(c, cards);
  return cardResources(c, cards).some((r) => mayTeam(review, team, r, verb));
}
