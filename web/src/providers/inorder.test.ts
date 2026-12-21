import { describe, expect, it } from "vitest";
import type { Provider } from "./types";
import { inOrderProvider } from "./inorder";

// Reported on the live board (2026-12-14): cards dragged quickly one after
// another sometimes sprang back. Two writes in flight at once may be taken
// by the server in either order, so a card moved twice could end where it
// was moved first; and a reload answered while a write was still in flight
// replaced the board with a listing that did not hold it yet.

const deferred = () => {
  let resolve!: (v?: unknown) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
};

const fake = (log: string[], gates: Map<string, ReturnType<typeof deferred>>) =>
  ({
    moveTo: (uid: string) => {
      log.push(`start ${uid}`);
      const g = deferred();
      gates.set(uid, g);
      return g.promise.then(() => {
        log.push(`end ${uid}`);
        return { moved: 1 };
      });
    },
    listCards: () => {
      log.push("list");
      return Promise.resolve({ cards: [] });
    },
    setPresence: () => {
      log.push("presence");
      return Promise.resolve();
    },
  }) as unknown as Provider;

describe("inOrderProvider", () => {
  it("sends a write only once the one before it was answered", async () => {
    const log: string[] = [];
    const gates = new Map<string, ReturnType<typeof deferred>>();
    const w = inOrderProvider(fake(log, gates));
    const first = w.provider.moveTo("a", {});
    const second = w.provider.moveTo("b", {});
    await Promise.resolve();
    expect(log).toEqual(["start a"]);
    gates.get("a")!.resolve();
    await first;
    await new Promise((r) => setTimeout(r, 0));
    expect(log).toEqual(["start a", "end a", "start b"]);
    gates.get("b")!.resolve();
    await second;
  });

  it("goes on with the next write when one fails, and the failure reaches its caller", async () => {
    const log: string[] = [];
    const gates = new Map<string, ReturnType<typeof deferred>>();
    const w = inOrderProvider(fake(log, gates));
    const first = w.provider.moveTo("a", {});
    const second = w.provider.moveTo("b", {});
    await Promise.resolve();
    gates.get("a")!.reject(new Error("conflict"));
    await expect(first).rejects.toThrow("conflict");
    await new Promise((r) => setTimeout(r, 0));
    expect(log).toContain("start b");
    gates.get("b")!.resolve();
    await second;
  });

  it("does not hold back a read or presence behind the writes", async () => {
    const log: string[] = [];
    const gates = new Map<string, ReturnType<typeof deferred>>();
    const w = inOrderProvider(fake(log, gates));
    void w.provider.moveTo("a", {});
    await new Promise((r) => setTimeout(r, 0));
    // The write is in flight, unanswered: the read and the presence go anyway.
    await w.provider.listCards({} as never);
    await w.provider.setPresence(null as never, null as never);
    expect(log).toEqual(["start a", "list", "presence"]);
    gates.get("a")!.resolve();
  });

  it("says when every write has been answered", async () => {
    const log: string[] = [];
    const gates = new Map<string, ReturnType<typeof deferred>>();
    const w = inOrderProvider(fake(log, gates));
    expect(w.busy()).toBe(false);
    void w.provider.moveTo("a", {});
    void w.provider.moveTo("b", {});
    expect(w.busy()).toBe(true);
    await new Promise((r) => setTimeout(r, 0));
    let idle = false;
    void w.idle().then(() => {
      idle = true;
    });
    gates.get("a")!.resolve();
    await new Promise((r) => setTimeout(r, 0));
    expect(idle).toBe(false);
    expect(w.busy()).toBe(true);
    gates.get("b")!.resolve();
    await new Promise((r) => setTimeout(r, 0));
    expect(idle).toBe(true);
    expect(w.busy()).toBe(false);
  });

  // Reported again on the live board (2026-12-21): a dropped card often
  // sprang back to where it stood. Every move ANYONE makes sends the other
  // tabs the board's whole order; one made by somebody else just before this
  // tab's drop reached the server arrives after the drop was drawn, carries
  // the order without it, and the server never sends this tab its own order
  // back to correct it. An answer the server put together before this tab's
  // write was applied cannot be told from a fresh one by itself: what tells
  // them apart is whether a write was in flight, or began, since it was asked.
  describe("whether something read from the server may predate this tab's writes", () => {
    it("is fresh when no write was made since it was asked for", () => {
      const w = inOrderProvider(fake([], new Map()));
      const mark = w.mark();
      expect(w.stale(mark)).toBe(false);
    });

    it("is stale while a write is in flight, the one asked for after it included", () => {
      const gates = new Map<string, ReturnType<typeof deferred>>();
      const w = inOrderProvider(fake([], gates));
      void w.provider.moveTo("a", {});
      expect(w.stale(w.mark())).toBe(true);
    });

    it("is stale when a write began after it was asked for, even once that write was answered", async () => {
      const gates = new Map<string, ReturnType<typeof deferred>>();
      const w = inOrderProvider(fake([], gates));
      const mark = w.mark();
      const write = w.provider.moveTo("a", {});
      await new Promise((r) => setTimeout(r, 0));
      gates.get("a")!.resolve();
      await write;
      await w.idle();
      expect(w.busy()).toBe(false);
      expect(w.stale(mark)).toBe(true);
      // Asked for again now, the answer holds the write.
      expect(w.stale(w.mark())).toBe(false);
    });

    it("is not made stale by a read or presence", async () => {
      const w = inOrderProvider(fake([], new Map()));
      const mark = w.mark();
      await w.provider.listCards({} as never);
      await w.provider.setPresence(null as never, null as never);
      expect(w.stale(mark)).toBe(false);
    });
  });
});
