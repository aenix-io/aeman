import type { Card as CardModel } from "../providers/types";
import { markOf } from "../placements";

/** Landing is the card in hand, drawn where it would come to rest — an
 *  outline, since it is not there yet, but otherwise the card being dragged:
 *  a review keeps its review stripe. Where it may not come to rest (next to
 *  a review nobody has taken, K10) the outline says so. Every board draws
 *  its drop this way: the Backlog, and the Me and Team boards (S22). */
export function Landing({ card, forbidden = false }: { card: CardModel; forbidden?: boolean }) {
  const mark = markOf(card);
  return (
    <div
      className={`card backlog-card${mark ? ` card-${mark}` : ""} backlog-card-landing${forbidden ? " backlog-card-landing-forbid" : ""}`}
      title={forbidden ? "A review nobody has taken stands on top until somebody takes it" : undefined}
    >
      <span className="card-title backlog-card-title">{card.title}</span>
    </div>
  );
}
