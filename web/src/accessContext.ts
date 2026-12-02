// The visitor's access review, handed down from App to the boards and the
// card pane so each can hide a control the server would refuse
// (docs/design/access.md). Null until the server has answered: the board
// then draws everything and the server's refusal is the answer.
import { createContext, useContext } from "react";

import type { Review } from "./access";

export const AccessContext = createContext<Review | null>(null);

/** useAccess is the visitor's review, or null before it arrives. */
export function useAccess(): Review | null {
  return useContext(AccessContext);
}
