// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { fileURLToPath, URL } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { msw } from "msw/vite";
import { loadEnv } from "vite";
import { defineConfig } from "vitest/config";

import { mockLogin } from "./mock-login.ts";

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "VARCO_");
  const backend = env.VARCO_BACKEND_URL ?? "http://localhost:8080";

  return {
    // The build goes straight to the directory the Go binary embeds. public/
    // holds a .gitkeep, which restores the committed placeholder after Vite has
    // emptied dist.
    build: { outDir: "dist", emptyOutDir: true },
    plugins: [react(), tailwindcss(), msw(), mockLogin()],
    resolve: {
      alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
    },
    server: {
      // The tests read the API contract, which lives outside the panel. Vite
      // denies it by default in some checkouts (a git worktree, for one): only
      // the contract is added to the folder of the panel.
      fs: { allow: [".", "../api"] },
      // Regular expressions: a plain "/api" would also catch the /apis page.
      // The origin is left untouched, the backend checks it on writes.
      proxy: {
        "^/api(/|\\?|$)": { target: backend, changeOrigin: false },
        "^/auth(/|\\?|$)": { target: backend, changeOrigin: false },
      },
    },
    test: {
      // The browser checks of e2e-browser/ are Playwright's, not Vitest's.
      include: ["src/**/*.test.{ts,tsx}"],
      environment: "jsdom",
      // Relative request URLs are resolved against this address.
      environmentOptions: { jsdom: { url: "http://localhost:5173" } },
      setupFiles: ["./src/test/setup.ts"],
      restoreMocks: true,
    },
  };
});
