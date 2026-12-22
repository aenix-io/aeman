/** ZoneFold is the arrow at the cut of the Me board's plan (zonefold.ts):
 *  "v" while what is below it is folded away, "^" once it is unfolded. */
export function ZoneFold({ open, below, onToggle }: { open: boolean; below: number; onToggle: () => void }) {
  const label = open ? "Show less" : `Show ${below} more`;
  return (
    <button type="button" className="zone-fold" aria-expanded={open} aria-label={label} title={label} onClick={onToggle}>
      <svg className={open ? "open" : undefined} width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
        <path d="M3 5.5 8 10.5 13 5.5" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    </button>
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
