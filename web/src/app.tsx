// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { RouterProviderProps } from "react-router";
// The one of "react-router/dom" can apply a navigation at once, which fields bound
// to the address need.
import { RouterProvider } from "react-router/dom";

import { ThemeProvider } from "@/components/theme-provider";
import { SessionProvider } from "@/session/session-provider";

export function App({ router }: Pick<RouterProviderProps, "router">) {
  return (
    <ThemeProvider>
      <SessionProvider router={router}>
        <RouterProvider router={router} />
      </SessionProvider>
    </ThemeProvider>
  );
}
