// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ComponentProps } from "react";
import { useMutation } from "@tanstack/react-query";
import { LogOutIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { browser } from "@/session/browser";
import { useSession } from "@/session/context";
import { departure } from "@/session/departure";
import { signedOutPath } from "@/session/login";
import { logout } from "@/session/logout";

export function SignOutButton(
  props: Pick<
    ComponentProps<typeof Button>,
    "variant" | "size" | "className" | "title"
  >,
) {
  const { setSigningOut } = useSession();
  const signOut = useMutation({
    mutationFn: logout,
    onMutate: () => setSigningOut(true),
    onError: () => setSigningOut(false),
    // A new page, so that nothing read in this session stays in memory.
    onSuccess: () => {
      departure.expected = true;
      browser.replace(signedOutPath);
    },
  });

  return (
    <>
      <Button
        {...props}
        disabled={signOut.isPending || signOut.isSuccess}
        onClick={() => signOut.mutate()}
      >
        <LogOutIcon aria-hidden />
        Sign out
      </Button>
      {signOut.isError && (
        <p role="alert" className="text-xs text-destructive">
          Sign out failed. You are still signed in.
        </p>
      )}
    </>
  );
}
