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
});
