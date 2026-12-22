import { describe, expect, it } from "vitest";
import { cutAfter, foldFrom } from "./zonefold";

// Rows as the board draws them: a task, or " x" for a subtask under it.
const cut = (gray: string[], green: string[] = []) => cutAfter([gray, green], 4, (r) => r.startsWith(" "));

describe("where the plan of a day board is cut", () => {
  it("is not cut with four tasks or fewer in the two bands together", () => {
    expect(cut([])).toBeNull();
    expect(cut(["a", "b", "c", "d"])).toBeNull();
    expect(cut(["a", "b"], ["x", "y"])).toBeNull();
  });

  it("is cut in the planned band after its fourth task, the whole green band below", () => {
    expect(cut(["a", "b", "c", "d", "e"])).toEqual({ band: 0, at: 4, below: 1 });
    expect(cut(["a", "b", "c", "d", "e"], ["x", "y"])).toEqual({ band: 0, at: 4, below: 3 });
  });

  it("counts on into the green band when the planned one holds fewer than four", () => {
    expect(cut(["a", "b", "c"], ["x", "y", "z"])).toEqual({ band: 1, at: 1, below: 2 });
    expect(cut([], ["v", "w", "x", "y", "z"])).toEqual({ band: 1, at: 4, below: 1 });
  });

  it("stands at the planned band's end when that band holds exactly four", () => {
    expect(cut(["a", "b", "c", "d"], ["x"])).toEqual({ band: 0, at: 4, below: 1 });
  });

  it("does not count subtasks, and keeps the fourth task's above the cut", () => {
    expect(cut(["a", " a1", "b", "c", "d", " d1"])).toBeNull();
    expect(cut(["a", " a1", "b", "c", "d", " d1", "e", " e1", "f"])).toEqual({ band: 0, at: 6, below: 2 });
  });
});

describe("where the fold of the Me board begins", () => {
  const fold = (gray: string[], green: string[] = []) => {
    const c = cut(gray, green);
    return c && foldFrom([gray, green], c);
  };

  it("begins at the cut when the band goes on below it", () => {
    expect(fold(["a", "b", "c", "d", "e"], ["x"])).toEqual({ band: 0, at: 4, below: 2 });
    expect(fold(["a", "b"], ["x", "y", "z"])).toEqual({ band: 1, at: 2, below: 1 });
  });

  it("begins in the green band when the planned one ends at the cut: the next card is a green one", () => {
    expect(fold(["a", "b", "c", "d"], ["x", "y"])).toEqual({ band: 1, at: 0, below: 2 });
  });
});
