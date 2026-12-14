// A provider whose WRITES go to the server one at a time, in the order the
// person made them, and which says when none is in flight.
//
// Dragging cards quickly one after another put several writes in flight at
// once. The server may take them in any order, so a card moved twice could
// end where it was moved first; and a reload answered while a write was
// still in flight replaced the board with a listing that did not hold it
// yet. Either way the card sprang back to an older place (reported
// 2026-12-14). The server answers a write from its cache at once, so a write
// waiting for the one before it waits milliseconds; reads do not wait.

import type { Provider } from "./types";

// What does not wait: reads, a dry run, and presence — "who is looking at
// what" says nothing about the board and must not queue behind a write.
const UNORDERED = new Set([
  "loadBoard",
  "listCards",
  "getCard",
  "listLinks",
  "listLog",
  "listDayLogs",
  "listNotes",
  "previewUnassign",
  "setPresence",
]);

export interface InOrder {
  provider: Provider;
  /** busy says whether a write is in flight or waiting. */
  busy: () => boolean;
  /** idle resolves once every write made so far has been answered. */
  idle: () => Promise<void>;
}

export function inOrderProvider(inner: Provider): InOrder {
  let tail: Promise<unknown> = Promise.resolve();
  let pending = 0;
  const provider = new Proxy(inner, {
    get(target, prop, receiver) {
      const value = Reflect.get(target, prop, receiver) as unknown;
      if (typeof value !== "function") {
        return value;
      }
      const call = (value as (...args: unknown[]) => Promise<unknown>).bind(target);
      if (UNORDERED.has(String(prop))) {
        return call;
      }
      return (...args: unknown[]) => {
        pending++;
        const run = tail.then(() => call(...args));
        // The next write waits for this one whatever its answer; the answer,
        // a failure included, goes to the caller.
        tail = run.then(
          () => undefined,
          () => undefined,
        );
        void tail.then(() => {
          pending--;
        });
        return run;
      };
    },
  }) as Provider;
  return {
    provider,
    busy: () => pending > 0,
    idle: async () => {
      // A write made while waiting joins the wait.
      while (pending > 0) {
        await tail;
        await Promise.resolve();
      }
    },
  };
}
