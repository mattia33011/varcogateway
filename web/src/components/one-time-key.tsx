// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { cn } from "cn";
import { CheckIcon, CopyIcon } from "lucide-react";

import { Tag } from "@/components/tag";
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
      className="flex flex-col gap-3.5 rounded-xl border border-primary-border bg-primary-soft-2 p-4 sm:p-5"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <p
          role="alert"
          className="min-w-0 flex-1 basis-60 text-[13px] text-primary-text"
        >
          This is the only time you see it. Copy it now and store it where the
          application that calls the API can read it. Varco keeps only the hash
          of the key, so nobody can show it again. If it is lost, revoke it and
          create another.
        </p>
        <Tag tone="caution">Shown once</Tag>
      </div>
      <div className="flex flex-wrap items-center gap-2.5">
        <code
          tabIndex={0}
          aria-label="Key value"
          className="min-w-0 flex-1 basis-60 rounded-md border border-primary-border bg-code px-4 py-3.5 font-mono text-[15px] break-all text-code-strong select-all"
        >
          {value}
        </code>
        <Button type="button" size="lg" onClick={onCopy}>
          {copied ? <CheckIcon aria-hidden /> : <CopyIcon aria-hidden />}
          {copied ? "Copied" : "Copy key"}
        </Button>
      </div>
      {/* Empty until a copy: it takes no room, and cancels the gap above it. */}
      <p
        role="status"
        className={cn("text-[13px] text-primary-text", !message && "-mt-3.5")}
      >
        {message}
      </p>
    </section>
  );
}
