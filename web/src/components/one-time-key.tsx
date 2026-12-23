// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { cn } from "cn";
import { CheckIcon, CopyIcon } from "lucide-react";

import { Button } from "@/components/ui/button";

/**
 * The value of a new Key, once. It only draws what it is given: the value is
 * not stored here or anywhere else, and goes away with the component. The
 * `message` is the answer to a copy, in a live region that exists before it is
 * filled, so a screen reader announces it.
 */
export function OneTimeKey({
  value,
  copied,
  message,
  onCopy,
}: {
  value: string;
  /** The key was copied: the button says so. */
  copied: boolean;
  /** What to announce after a copy, or why it failed. */
  message: string;
  onCopy: () => void;
}) {
  return (
    <section
      aria-label="Key shown once"
      className="flex flex-col gap-4 rounded-[20px] bg-rail p-5 text-on-rail sm:p-6"
    >
      <code
        tabIndex={0}
        aria-label="Key value"
        className="rounded-md font-mono text-lg leading-snug font-medium break-all outline-none select-all focus-visible:ring-2 focus-visible:ring-on-rail focus-visible:ring-offset-4 focus-visible:ring-offset-rail sm:text-xl"
      >
        {value}
      </code>
      <p role="alert" className="text-sm text-pretty">
        <strong className="font-semibold">Shown once.</strong> This is the only
        time you see it: store it where the application that calls the API can
        read it. Varco keeps only the hash of the key, so nobody can show it
        again. If it is lost, revoke it and create another.
      </p>
      <Button
        type="button"
        size="lg"
        onClick={onCopy}
        className="self-start bg-on-rail text-white hover:bg-on-rail/85 focus-visible:ring-on-rail focus-visible:ring-offset-2 focus-visible:ring-offset-rail"
      >
        {copied ? <CheckIcon aria-hidden /> : <CopyIcon aria-hidden />}
        {copied ? "Copied" : "Copy key"}
      </Button>
      {/* Empty until a copy: it takes no room, and cancels the gap above it. */}
      <p role="status" className={cn("text-sm", !message && "-mt-4")}>
        {message}
      </p>
    </section>
  );
}
