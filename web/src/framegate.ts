// What may be applied of the frames the watch brings (G100).
//
// The server spares a tab the echo of its own writes, and a write's answer
// and the watch are two connections. So a frame about somebody else's change
// may have been built before this tab's write and arrive after it: applied,
// it puts the card just dropped back where it stood, and no echo comes to
// undo it. Every frame carries the board's sequence number, a write's answer
// the number the write took, and a frame numbered below the last write is
// never applied: the board is listed again instead, once, since the listing
// holds everything such frames say.

import type { WatchFrame } from "./api/resources";

export interface FrameGateOptions {
  /** Applies a frame to the board. */
  apply: (frame: WatchFrame) => void;
  /** Lists the board again. */
  relist: () => void;
  /** Whether a write of this tab's is on its way, and when none is. */
  busy: () => boolean;
  idle: () => Promise<void>;
  /** The sequence number of this tab's last answered write, 0 for none. */
  written: () => number;
}

export interface FrameGate {
  take: (frame: WatchFrame) => void;
  /** Drops what is held: the watch it came from is gone. */
  close: () => void;
}

/** The frames that carry what a write of this tab's may have changed. */
const JUDGED = new Set<WatchFrame["kind"]>(["Card", "Ordering"]);

export function frameGate({ apply, relist, busy, idle, written }: FrameGateOptions): FrameGate {
  let held: WatchFrame[] = [];
  let waiting = false;
  let closed = false;
  // The write the board was last listed again for: that listing holds it and
  // everything older, so further frames older than it say nothing new.
  let relistedFor = 0;

  const judge = (frame: WatchFrame) => {
    const own = written();
    const seq = "seq" in frame ? frame.seq : undefined;
    if (seq === undefined || seq >= own) {
      apply(frame);
      return;
    }
    if (relistedFor !== own) {
      relistedFor = own;
      relist();
    }
  };

  // While a write is on its way nobody knows its number yet: the frames wait
  // for the answer, in the order they came.
  const wait = () => {
    if (waiting) {
      return;
    }
    waiting = true;
    // One gesture may be two writes, the second made by whoever awaited the
    // first: a turn of the event loop lets it begin before anything is judged.
    void idle().then(() =>
      setTimeout(() => {
        waiting = false;
        if (closed) {
          return;
        }
        if (busy()) {
          wait();
          return;
        }
        const now = held;
        held = [];
        now.forEach(judge);
      }, 0),
    );
  };

  return {
    take: (frame) => {
      if (!JUDGED.has(frame.kind)) {
        apply(frame);
        return;
      }
      if (held.length > 0 || busy()) {
        held.push(frame);
        wait();
        return;
      }
      judge(frame);
    },
    close: () => {
      closed = true;
      held = [];
    },
  };
}
