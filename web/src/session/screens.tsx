// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";

import type { Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { hasKeptEdits } from "@/apis/kept-edits";
import { CodeBlock } from "@/components/code-block";
import { Gate, type GateKind } from "@/components/gate";
import { Button } from "@/components/ui/button";
import { loginUrl } from "@/session/login";
import { SignOutButton } from "@/session/sign-out-button";

/** A page with one message, shown instead of the panel, next to its gate. */
function Screen({
  title,
  gate,
  children,
}: {
  title: string;
  gate: GateKind;
  children: ReactNode;
}) {
  return (
    <main className="mx-auto flex min-h-svh max-w-[1000px] flex-col items-center justify-center gap-10 p-6 md:flex-row md:gap-20">
      <title>{`${title} · Varco`}</title>
      <Gate kind={gate} className="size-32 md:size-60" />
      <div className="flex w-full max-w-[540px] flex-col items-start gap-5">
        <h1 className="text-[clamp(2rem,4vw,2.875rem)] leading-[1.05] font-semibold tracking-[-0.035em] text-balance">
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
  <p className="text-lg text-pretty text-text-2">{children}</p>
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
    <Screen title="Redirecting to sign in" gate="waiting">
      <Text>If nothing happens, continue by hand.</Text>
      <KeptEdits />
      <LoginLink returnTo={returnTo} label="Continue to sign in" />
    </Screen>
  );
}

export function SignInRequiredScreen({ returnTo }: { returnTo: string }) {
  return (
    <Screen title="Sign-in required" gate="draft">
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
    <Screen title="Signed out" gate="draft">
      <Text>
        Your session in Varco has ended. Your identity provider may still keep
        you signed in.
      </Text>
      <KeptEdits />
      <LoginLink returnTo="/" label="Sign in" />
    </Screen>
  );
}

export function NoAccessScreen({
  me,
  onRetry,
}: {
  me: Schemas["Me"];
  onRetry: () => void;
}) {
  return (
    <Screen title="No access" gate="error">
      <Text>
        You are signed in, but you do not have the permissions needed to use
        this panel. They are granted in the cluster: send this to whoever runs
        Varco.
      </Text>
      <div className="w-full">
        <CodeBlock
          label="Your identity"
          text={[
            `User    ${me.user}`,
            `Groups  ${me.groups.join("\n        ") || "none"}`,
          ].join("\n")}
        />
      </div>
      <div className="flex flex-wrap gap-2.5">
        <Button onClick={onRetry}>Try again</Button>
        <SignOutButton variant="outline" />
      </div>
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
    <Screen title="Varco is not available" gate="error">
      <p role="alert" className="text-lg text-pretty break-words text-text-2">
        {explain(error)}
      </p>
      <Button onClick={onRetry}>Try again</Button>
    </Screen>
  );
}
