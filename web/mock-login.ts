// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ServerResponse } from "node:http";

import type { Plugin } from "vite";

// The login is a navigation, which the mocks of the browser cannot answer: in
// mock mode the dev server offers this page in its place. The key is the one of
// src/mocks/scenario.ts.
const page = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <meta name="color-scheme" content="light dark" />
    <title>Mock login · Varco</title>
  </head>
  <body style="font: 14px system-ui, sans-serif; padding: 2rem">
    <h1>Mock login</h1>
    <p>Sign in as:</p>
    <p>
      <button data-scenario="editor">Editor</button>
      <button data-scenario="read-only">Read-only</button>
      <button data-scenario="no-access">No access</button>
    </p>
    <script>
      const asked = new URLSearchParams(location.search).get("returnTo") || "/";
      const target = new URL(asked, location.origin);
      const back = target.origin === location.origin ? target.href : "/";
      for (const button of document.querySelectorAll("button")) {
        button.addEventListener("click", () => {
          sessionStorage.setItem("varco-mock-scenario", button.dataset.scenario);
          location.replace(back);
        });
      }
    </script>
  </body>
</html>
`;

function answer(_request: unknown, response: ServerResponse) {
  response.setHeader("Content-Type", "text/html; charset=utf-8");
  response.end(page);
}

export function mockLogin(): Plugin {
  return {
    name: "varco-mock-login",
    apply: (_config, { mode }) => mode === "mock",
    // Added before the proxy of the dev server, so it answers first. The preview
    // server of the mock build (the browser checks) offers it as well.
    configureServer(server) {
      server.middlewares.use("/auth/login", answer);
    },
    configurePreviewServer(server) {
      server.middlewares.use("/auth/login", answer);
    },
  };
}
