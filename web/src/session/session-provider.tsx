// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState, type ReactNode } from "react";
import { QueryClientProvider } from "@tanstack/react-query";
import type { RouterProviderProps } from "react-router";

import { createQueryClient } from "@/api/query-client";
import { SessionContext } from "@/session/context";
import { startLogin, type SignIn } from "@/session/login";

/** The query client, and what happens when it finds no session. */
export function SessionProvider({
  router,
  children,
}: Pick<RouterProviderProps, "router"> & { children: ReactNode }) {
  const [signIn, setSignIn] = useState<SignIn>();
  const [{ queryClient, setSigningOut }] = useState(() => {
    let signingOut = false;
    let lost = false;
    return {
      setSigningOut: (value: boolean) => {
        signingOut = value;
      },
      queryClient: createQueryClient(() => {
        // Many requests can fail together: one answer is enough.
        if (lost || signingOut) {
          return;
        }
        lost = true;
        const { pathname, search, hash } = router.state.location;
        setSignIn(startLogin(pathname + search + hash));
      }),
    };
  });

  return (
    <SessionContext value={{ signIn, setSigningOut }}>
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    </SessionContext>
  );
}
