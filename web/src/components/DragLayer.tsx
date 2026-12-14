import { forwardRef, useImperativeHandle, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import type { Mark, Point } from "../dragdrop";

/** What a board tells its drag layer while a card is in hand. Both are
 *  cheap: the copy is moved by its transform alone, and the mark is the
 *  layer's own state — neither redraws a single card of the board. */
export interface DragLayerHandle {
  /** The pointer is here now. */
  move: (at: Point) => void;
  /** Where a drop would land, or nothing. */
  mark: (mark: Mark | null) => void;
}

interface DragLayerProps {
  /** The lifted card's copy. */
  children: ReactNode;
  /** Where the pointer held the card, from its top-left corner. */
  grab: Point;
  /** The card's width, so the copy is drawn the size it was. */
  width: number;
  /** The pointer when the drag began. */
  at: Point;
}

const place = (at: Point, grab: Point) => `translate3d(${at.x - grab.x}px, ${at.y - grab.y}px, 0)`;

/**
 * DragLayer draws a drag over the page: a copy of the lifted card that
 * follows the pointer at the place it was grabbed (position: fixed, moved
 * by its transform — no layout), and the mark of where it would land, a
 * line or an outlined card (dragdrop.markOf). It takes no room and no
 * pointer: the list under it never moves.
 */
export const DragLayer = forwardRef<DragLayerHandle, DragLayerProps>(function DragLayer(
  { children, grab, width, at },
  ref,
) {
  const copy = useRef<HTMLDivElement | null>(null);
  const [mark, setMark] = useState<Mark | null>(null);
  const grabRef = useRef(grab);
  grabRef.current = grab;
  useImperativeHandle(
    ref,
    () => ({
      move: (p) => {
        if (copy.current) {
          copy.current.style.transform = place(p, grabRef.current);
        }
      },
      mark: (m) => setMark((cur) => (sameMark(cur, m) ? cur : m)),
    }),
    [],
  );
  if (typeof document === "undefined") {
    return null;
  }
  return createPortal(
    <>
      {mark?.kind === "line" && (
        <div
          className="drag-mark-line"
          style={{ top: mark.top, left: mark.left, width: Math.max(mark.right - mark.left, 0) }}
        />
      )}
      {mark?.kind === "box" && (
        <div
          className="drag-mark-box"
          style={{
            top: mark.top,
            left: mark.left,
            width: Math.max(mark.right - mark.left, 0),
            height: Math.max(mark.bottom - mark.top, 0),
          }}
        />
      )}
      <div ref={copy} className="dnd-overlay drag-copy" style={{ width, transform: place(at, grab) }}>
        {children}
      </div>
    </>,
    document.body,
  );
});

function sameMark(a: Mark | null, b: Mark | null): boolean {
  if (a === null || b === null) {
    return a === b;
  }
  if (a.kind !== b.kind || a.top !== b.top || a.left !== b.left || a.right !== b.right) {
    return false;
  }
  return a.kind !== "box" || (b.kind === "box" && a.bottom === b.bottom);
}
