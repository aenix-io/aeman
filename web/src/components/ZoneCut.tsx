import { SubsChevron } from "./Card";

/** ZoneFold is the arrow at the cut of the Me board's plan
 *  (zonefold.ts): what is below it is folded away until it is pressed. */
export function ZoneFold({ open, below, onToggle }: { open: boolean; below: number; onToggle: () => void }) {
  return (
    <button type="button" className="zone-fold" aria-expanded={open} onClick={onToggle}>
      <SubsChevron expanded={open} />
      {open ? "Show less" : `${below} more`}
    </button>
  );
}

/** ZoneLine is the line the Team board draws at the same cut. */
export function ZoneLine() {
  return <div className="zone-line" role="separator" />;
}
