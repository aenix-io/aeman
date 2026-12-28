// @vitest-environment happy-dom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { CardDetail } from "./CardDetail";
import type { Board, Card, Provider } from "../providers/types";

// Closing the card drawer by a click beside it (S15). The drawer opens on a
// click and its backdrop covers the board at once, so the second click of a
// double click on a card lands on the backdrop.

const board = { title: "t", url: "", cards: [], teams: [], members: [], domains: [] } as unknown as Board;
const card = { itemId: "tmp-1", title: "A card", assignees: [], description: "", notes: [] } as unknown as Card;

let host: HTMLDivElement;
let root: Root;
const onClose = vi.fn();
const clickOn = (selector: string, detail: number) =>
  act(() => {
    document.querySelector(selector)!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, detail }));
  });

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  onClose.mockReset();
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
  act(() =>
    root.render(
      <CardDetail
        card={card}
        board={board}
        provider={{} as Provider}
        onClose={onClose}
        reload={vi.fn()}
        patchCard={vi.fn()}
        onReveal={vi.fn()}
        onOpenCard={vi.fn()}
      />,
    ),
  );
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("a click beside the card drawer", () => {
  it("closes it", () => {
    clickOn(".drawer-backdrop", 1);
    expect(onClose).toHaveBeenCalledOnce();
  });

  // Reported 2026-12-28: a double click on a selected card opened the drawer
  // and closed it at once.
  it("does not close it as the second click of the double click that opened it", () => {
    clickOn(".drawer-backdrop", 2);
    expect(onClose).not.toHaveBeenCalled();
    clickOn(".drawer-backdrop", 1);
    expect(onClose).toHaveBeenCalledOnce();
  });

  it("is not a click inside it", () => {
    clickOn(".card-drawer", 1);
    expect(onClose).not.toHaveBeenCalled();
  });
});
