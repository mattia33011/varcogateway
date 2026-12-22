// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";

import type { Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { hasKeptEdits } from "@/apis/kept-edits";
import { Brand } from "@/components/brand";
import { Button } from "@/components/ui/button";
import { loginUrl } from "@/session/login";
import { SignOutButton } from "@/session/sign-out-button";

/** A page with a single framed message, shown instead of the panel. */
function Screen({ title, children }: { title: string; children: ReactNode }) {
  return (
    <main className="flex min-h-svh flex-col items-center justify-center gap-8 p-4">
      <title>{`${title} · Varco`}</title>
      <Brand className="h-8" />
      <div className="flex w-full max-w-[440px] flex-col gap-4 rounded-xl border bg-card p-6 text-center sm:p-8">
        <h1 className="text-2xl font-semibold tracking-tight text-balance">
          {title}
        </h1>
        {children}
      </div>
    </main>
  );
}

/** So that leaving for the login does not look like losing work. */
function KeptEdits() {
  return hasKeptEdits() ? (
    <p role="status" className="text-pretty text-muted-foreground">
      Unsaved edits are kept in this tab. Sign in with the same account to get
      them back.
    </p>
  ) : null;
}

const Text = ({ children }: { children: ReactNode }) => (
  <p className="text-balance text-muted-foreground">{children}</p>
);

// A real link: the login is a page of the backend, not a route of the panel.
function LoginLink({ returnTo, label }: { returnTo: string; label: string }) {
  return (
    <Button asChild>
      <a href={loginUrl(returnTo)}>{label}</a>
    </Button>
  );
}

export function LoadingScreen() {
  return (
    <main className="flex min-h-svh items-center justify-center p-4">
      <p role="status" className="text-[13px] text-muted-foreground">
        Loading…
      </p>
    </main>
  );
}

export function RedirectingScreen({ returnTo }: { returnTo: string }) {
  return (
    <Screen title="Redirecting to sign in">
      <Text>If nothing happens, continue by hand.</Text>
      <KeptEdits />
      <LoginLink returnTo={returnTo} label="Continue to sign in" />
    </Screen>
  );
}

export function SignInRequiredScreen({ returnTo }: { returnTo: string }) {
  return (
    <Screen title="Sign-in required">
      <Text>
        There is no session. If this comes back after you sign in, check that
        you opened the panel at its public address and that the browser accepts
        its cookie.
      </Text>
      <KeptEdits />
      <LoginLink returnTo={returnTo} label="Sign in" />
    </Screen>
  );
}

export function SignedOutScreen() {
  return (
    <Screen title="Signed out">
      <Text>
        Your session in Varco has ended. Your identity provider may still keep
        you signed in.
      </Text>
      <KeptEdits />
      <LoginLink returnTo="/" label="Sign in" />
    </Screen>
  );
}

export function NoAccessScreen({ me }: { me: Schemas["Me"] }) {
  return (
    <Screen title="No access">
      <Text>
        You are signed in, but you do not have the permissions needed to use
        this panel. They are granted in the cluster.
      </Text>
      <dl className="flex flex-col gap-4 rounded-lg border border-hairline bg-code p-4 text-left break-words">
        <div>
          <dt className="text-xs font-medium tracking-wider text-muted-foreground uppercase">
            User
          </dt>
          <dd className="mt-1 font-mono text-[13px]">{me.user}</dd>
        </div>
        <div>
          <dt className="text-xs font-medium tracking-wider text-muted-foreground uppercase">
            Groups
          </dt>
          <dd className="mt-1 font-mono text-[13px]">
            {me.groups.length > 0 ? (
              <ul aria-label="Groups" className="flex flex-wrap gap-1.5">
                {me.groups.map((group) => (
                  <li
                    key={group}
                    className="rounded-md bg-primary-soft px-2 py-0.5 text-xs text-primary"
                  >
                    {group}
                  </li>
                ))}
              </ul>
            ) : (
              <span className="font-sans text-muted-foreground">No groups</span>
            )}
          </dd>
        </div>
      </dl>
      <SignOutButton variant="outline" />
    </Screen>
  );
}

export function UnavailableScreen({
  error,
  onRetry,
}: {
  error: Error;
  onRetry: () => void;
}) {
  return (
    <Screen title="Varco is not available">
      <p role="alert" className="text-pretty break-words text-muted-foreground">
        {explain(error)}
      </p>
      <Button onClick={onRetry}>Try again</Button>
    </Screen>
  );
}
