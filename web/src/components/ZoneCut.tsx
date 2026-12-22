import type { ReactNode } from "react";

/** ZoneFold is the arrow at the cut of the Me board's plan (zonefold.ts):
 *  "v" while what is below it is folded away, "^" once it is unfolded.
 *  Folded, the next card shows through under it and fades out — a picture
 *  only: nothing in it can be pressed, and no drop lands by it. */
export function ZoneFold({
  open,
  below,
  peek,
  onToggle,
}: {
  open: boolean;
  below: number;
  peek: () => ReactNode;
  onToggle: () => void;
}) {
  const label = open ? "Show less" : `Show ${below} more`;
  const arrow = (
    <button type="button" className="zone-fold" aria-expanded={open} aria-label={label} title={label} onClick={onToggle}>
      <svg className={open ? "open" : undefined} width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
        <path d="M3 5.5 8 10.5 13 5.5" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    </button>
  );
  return open ? (
    arrow
  ) : (
    <div className="zone-folded">
      <div className="zone-peek" inert>
        {peek()}
      </div>
      {arrow}
    </div>
  );
}

/** ZoneDots is the three dots the Team board draws at the same cut. */
export function ZoneDots() {
  return (
    <div className="zone-dots" data-drag-spacer="" role="separator">
      <span />
      <span />
      <span />
    </div>
  );
}
