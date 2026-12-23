// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState } from "react";
import { CheckIcon, CopyIcon } from "lucide-react";

import { Button } from "@/components/ui/button";

/** A command to copy. */
export function CodeBlock({ label, text }: { label: string; text: string }) {
  const [copied, setCopied] = useState<"done" | "failed">();

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied("done");
    } catch {
      setCopied("failed");
    }
  }

  return (
    <div className="overflow-hidden rounded-lg border bg-code">
      <div className="flex min-h-11 items-center justify-between gap-3 border-b pr-1 pl-4 text-[13px] text-text-3">
        <span>{label}</span>
        <div className="flex items-center gap-2">
          <span aria-live="polite">
            {copied === "done" && <span className="sr-only">Copied.</span>}
            {copied === "failed" && "Not copied: select the text and copy it."}
          </span>
          <Button variant="ghost" onClick={() => void copy()}>
            {copied === "done" ? (
              <CheckIcon aria-hidden />
            ) : (
              <CopyIcon aria-hidden />
            )}
            {copied === "done" ? "Copied" : "Copy"}
          </Button>
        </div>
      </div>
      <pre
        tabIndex={0}
        aria-label={label}
        className="overflow-x-auto px-4 py-4 text-[13px] leading-relaxed outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
      >
        {text}
      </pre>
    </div>
  );
}
