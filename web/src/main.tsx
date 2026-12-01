import { StrictMode, Suspense, lazy } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { isSalesPath } from "./sales/routes";
import { migrateStorage } from "./storagemigrate";
import "./styles.css";

// Before anything reads a remembered choice: the Strategy board's keys move to the
// Strategy board's names.
migrateStorage();

const container = document.getElementById("root");
if (!container) {
  throw new Error("missing #root element");
}

// The sales module lives at /sales and loads as its own chunk, so the board's
// bundle stays as it was.
const SalesApp = lazy(() => import("./sales/SalesApp"));

createRoot(container).render(
  <StrictMode>
    {isSalesPath(window.location.pathname) ? (
      <Suspense fallback={null}>
        <SalesApp />
      </Suspense>
    ) : (
      <App />
    )}
  </StrictMode>,
);
