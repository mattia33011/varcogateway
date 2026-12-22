// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter } from "react-router";

import { App } from "@/app";
import { routes } from "@/routes";
import "@/index.css";

async function start(root: HTMLElement) {
  // `npm run dev:mock` answers the API in the browser; `?mock=` picks one of the
  // scenarios of src/mocks/state.ts. `npm run build:mock` builds the same panel
  // for the browser checks (e2e-browser/). The condition is false in the
  // default build, which keeps the mocks out of the panel.
  if (import.meta.env.MODE === "mock") {
    const { startMocks } = await import("@/mocks/browser");
    await startMocks();
  }
  createRoot(root).render(
    <StrictMode>
      <App router={createBrowserRouter(routes)} />
    </StrictMode>,
  );
}

const root = document.getElementById("root");
if (!root) {
  throw new Error("There is no #root element.");
}
void start(root);
