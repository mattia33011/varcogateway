// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Fragment, type ReactNode } from "react";
import { cn } from "cn";

/**
 * The gate: the mark of Varco, drawn by the state of what it guards. The shape
 * changes with the state, not the color alone, and the word is always written
 * next to it: the drawing is decorative.
 */
export type GateKind =
  /** Working, and a Key is required. */
  | "ready"
  /** Working, and open to anyone: nothing enters by itself. */
  | "public"
  | "waiting"
  /** Something is wrong: the gate is barred. */
  | "error"
  /** Not there yet, or not known. */
  | "draft";

const left = "M5 8h14l10 48h-9Z";
const right = "M59 8H45L35 56h9Z";

const shapes: Record<GateKind, ReactNode> = {
  ready: (
    <>
      <path d={left} className="fill-foreground" />
      <path d={right} className="fill-primary" />
      <circle cx="32" cy="20" r="5" className="fill-primary" />
    </>
  ),
  public: (
    <>
      <path d={left} className="fill-foreground" />
      <path d={right} className="fill-foreground" />
    </>
  ),
  waiting: (
    <>
      <path d={left} className="fill-foreground" />
      <path d={right} className="fill-warning" />
      <circle
        cx="32"
        cy="20"
        r="4"
        className="fill-none stroke-warning"
        strokeWidth="2.5"
      />
    </>
  ),
  error: (
    <>
      {/* The bars, cut where the bar across them passes. */}
      <path
        d="M5 8H19L22.65 25.5H10.47ZM14.53 38.5H25.35L29 56H20ZM59 8H45L41.35 25.5H53.53ZM49.47 38.5H38.65L35 56H44Z"
        className="fill-danger"
      />
      <path d="M2 32h60" className="stroke-danger" strokeWidth="6" />
    </>
  ),
  draft: (
    <g
      className="fill-none stroke-muted-foreground"
      strokeWidth="2.5"
      strokeDasharray="5 4"
    >
      <path d={left} />
      <path d={right} />
    </g>
  ),
};

export function Gate({
  kind,
  className,
}: {
  kind: GateKind;
  className?: string;
}) {
  return (
    <svg
      viewBox="2 4 60 56"
      aria-hidden
      data-gate={kind}
      className={cn("size-[30px] shrink-0", className)}
    >
      {shapes[kind]}
    </svg>
  );
}

/** An address or a host, that wraps between its parts before inside them. */
export const Wrapping = ({ parts }: { parts: string[] }) =>
  parts.map((part, index) => (
    <Fragment key={index}>
      {index > 0 && <wbr />}
      {part}
    </Fragment>
  ));

/**
 * An address that wraps after a slash or before a port, so that a number is not
 * cut in two while there is another place.
 */
export const Breakable = ({ children }: { children: string }) => (
  <Wrapping parts={children.match(/:?[^/:]*\/?/g)?.filter(Boolean) ?? []} />
);

/** Whether something passes between two points of the path. */
export type WireKind = "open" | "still" | "waiting" | "stopped" | "off";

export const Wire = ({ kind }: { kind: WireKind }) => (
  <span aria-hidden data-wire={kind} className="wire" />
);

/** One end of the path: what it is, its value, and a word or a way to set it. */
export function End({
  label,
  value,
  children,
}: {
  label: string;
  /** In the font of code: an address, a host, a name. */
  value?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="stage-end flex flex-col items-center gap-1.5 @min-[540px]:items-start">
      <span className="text-sm text-text-3">{label}</span>
      {value && (
        <code className="text-base font-medium wrap-anywhere md:text-[17px]">
          {value}
        </code>
      )}
      {children}
    </div>
  );
}

/** The band where the path is drawn, from one end to the other. */
export const Stage = ({ children }: { children: ReactNode }) => (
  <div className="stage rounded-[20px] bg-code px-5 py-8 md:px-8">
    {children}
  </div>
);
