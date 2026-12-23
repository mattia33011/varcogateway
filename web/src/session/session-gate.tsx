// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { useLocation } from "react-router";

import { ApiError } from "@/api/client";
import { meQuery } from "@/api/queries";
import { useSession } from "@/session/context";
import {
  LoadingScreen,
  NoAccessScreen,
  RedirectingScreen,
  SignInRequiredScreen,
  UnavailableScreen,
} from "@/session/screens";

/** Permissions are checked on every request, so they can change at any time. */
const readAgainEvery = 30_000;

/** Shows its content only to who has a session and the minimum permissions. */
export function SessionGate({ children }: { children: ReactNode }) {
  const { signIn } = useSession();
  const { pathname, search, hash } = useLocation();
  const returnTo = pathname + search + hash;
  const me = useQuery({
    ...meQuery,
    // Not before a first answer: until then the person decides when to retry.
    refetchInterval: (query) =>
      query.state.data && !signIn ? readAgainEvery : false,
  });

  if (signIn === "required") {
    return <SignInRequiredScreen returnTo={returnTo} />;
  }
  const unauthorized = me.error instanceof ApiError && me.error.status === 401;
  if (signIn === "redirecting" || (unauthorized && !me.data)) {
    return <RedirectingScreen returnTo={returnTo} />;
  }
  // A failure to read again leaves what is already known.
  if (me.data) {
    return me.data.canEnter ? (
      children
    ) : (
      <NoAccessScreen me={me.data} onRetry={() => void me.refetch()} />
    );
  }
  if (me.error) {
    return (
      <UnavailableScreen error={me.error} onRetry={() => void me.refetch()} />
    );
  }
  return <LoadingScreen />;
}
