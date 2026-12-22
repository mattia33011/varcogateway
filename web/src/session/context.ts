// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { createContext, useContext } from "react";

import type { SignIn } from "@/session/login";

export const SessionContext = createContext<{
  /** Set once the session is found to be missing. */
  signIn: SignIn | undefined;
  /** While signing out, a missing session must not start a login. */
  setSigningOut: (value: boolean) => void;
} | null>(null);

export function useSession() {
  const context = useContext(SessionContext);
  if (!context) {
    throw new Error("useSession must be used within a SessionProvider.");
  }
  return context;
}
