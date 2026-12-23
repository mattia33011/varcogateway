// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

/// <reference types="node" />
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";

// The CSS files are read from disk: Vitest answers an empty string for a
// stylesheet imported with ?raw.
const read = (relative: string) =>
  readFileSync(fileURLToPath(new URL(relative, import.meta.url)), "utf8");

const indexCss = read("../index.css");
const panelCss = read("./tokens.css");
const designCss = read("../../../docs/design/tokens.css");

type Tokens = Record<string, string>;

/** The declarations of the first block whose selector contains `selector`. */
function block(css: string, selector: string): Tokens {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  // A selector, or a token that the block declares.
  const match = [...stripped.matchAll(/([^{}]*)\{([^}]*)\}/g)].find(
    ([, head, body]) =>
      head!.replace(/\s+/g, " ").includes(selector) ||
      body!.includes(`${selector}:`),
  );
  if (!match?.[2]) {
    throw new Error(`No block for ${selector}.`);
  }
  const tokens: Tokens = {};
  for (const [, name, value] of match[2].matchAll(/--([\w-]+):\s*([^;]+);/g)) {
    tokens[name!] = value!.trim().toUpperCase();
  }
  return tokens;
}

const modes = {
  dark: '[data-theme="menta"]',
  light: '[data-theme="menta-light"]',
} as const;

/**
 * Where the panel departs from the Menta dark tokens of the design: token and
 * value, with the reason. Empty: every dark token of the design reaches the
 * contrast it is used at, see the pairs below.
 */
const corrections: Record<string, { value: string; why: string }> = {};

describe("Menta tokens", () => {
  for (const [mode, selector] of Object.entries(modes)) {
    it(`the ${mode} block of the panel is the one of the design`, () => {
      const panel = block(panelCss, selector);
      const design = { ...block(designCss, selector) };
      for (const [name, fix] of Object.entries(corrections)) {
        if (mode === "dark") design[name] = fix.value.toUpperCase();
      }
      expect(panel).toEqual(design);
    });
  }

  it("the radii and the control height are those of the design", () => {
    const wanted = [
      "radius-sm",
      "radius-md",
      "radius-lg",
      "radius-xl",
      "radius-pill",
      "control-h",
    ];
    const panel = block(panelCss, "--radius-sm");
    const design = block(designCss, "--radius-sm");
    for (const name of wanted) {
      expect(panel[name], name).toBe(design[name]);
    }
  });

  it("the radii of the Tailwind theme in index.css are the tokens", () => {
    const css = indexCss;
    const tokens = block(panelCss, "--radius-sm");
    for (const name of ["radius-sm", "radius-md", "radius-lg", "radius-xl"]) {
      const match = new RegExp(`--${name}:\\s*([^;]+);`).exec(css);
      expect(match?.[1]?.toUpperCase(), name).toBe(tokens[name]);
    }
  });

  it("every dark token has a light counterpart, and the other way round", () => {
    expect(Object.keys(block(panelCss, modes.light)).sort()).toEqual(
      Object.keys(block(panelCss, modes.dark)).sort(),
    );
  });
});

// WCAG 2.2 relative luminance and contrast ratio.
function channel(value: number) {
  const c = value / 255;
  return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
}
function luminance(hex: string) {
  const n = Number.parseInt(hex.slice(1), 16);
  return (
    0.2126 * channel((n >> 16) & 255) +
    0.7152 * channel((n >> 8) & 255) +
    0.0722 * channel(n & 255)
  );
}
function ratio(a: string, b: string) {
  const [x, y] = [luminance(a), luminance(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

const surfaces = [
  "bg",
  "surface",
  "surface-raised",
  "sidebar",
  "input",
  "code-bg",
  "row-hover",
];

type Pair = { fg: string; bg: string[]; min: number; use: string };

/**
 * The pairs the panel draws. 4.5 for text, 3 for the parts of a control that
 * identify it (WCAG 1.4.3, 1.4.11).
 */
const pairs: Pair[] = [
  { fg: "text", bg: surfaces, min: 4.5, use: "body text" },
  { fg: "text-2", bg: surfaces, min: 4.5, use: "secondary text" },
  { fg: "text-3", bg: surfaces, min: 4.5, use: "tertiary text" },
  { fg: "text-muted", bg: surfaces, min: 4.5, use: "muted text, table heads" },
  {
    fg: "text-muted",
    bg: ["badge-public-bg", "accent-soft", "accent-soft-2"],
    min: 4.5,
    use: "muted text on a tint",
  },
  { fg: "text-3", bg: ["badge-public-bg"], min: 4.5, use: "Public badge" },
  {
    fg: "code-strong",
    bg: ["code-bg", "danger-soft"],
    min: 4.5,
    use: "emphasis in code",
  },
  { fg: "accent", bg: surfaces, min: 4.5, use: "links and accent text" },
  {
    fg: "accent",
    bg: ["accent-soft", "accent-soft-2"],
    min: 4.5,
    use: "active navigation, tags",
  },
  {
    fg: "accent-text",
    bg: [...surfaces, "accent-soft", "accent-soft-2"],
    min: 4.5,
    use: "text in a mint box",
  },
  {
    fg: "on-accent",
    bg: ["accent", "accent-hover"],
    min: 4.5,
    use: "filled button",
  },
  {
    fg: "warning",
    bg: [...surfaces, "warning-soft"],
    min: 4.5,
    use: "warning text and Waiting",
  },
  {
    fg: "danger-text",
    bg: [...surfaces, "danger-soft"],
    min: 4.5,
    use: "danger text and Error",
  },
  {
    fg: "danger-body",
    bg: ["danger-soft"],
    min: 4.5,
    use: "body of a danger notice",
  },
  {
    fg: "badge-protected-text",
    bg: ["badge-protected-bg", "avatar-bg"],
    min: 4.5,
    use: "Protected badge, avatar",
  },
  {
    fg: "on-rail",
    bg: ["rail", "rail-hover"],
    min: 4.5,
    use: "navigation on the rail",
  },
  {
    fg: "rail",
    bg: ["on-rail"],
    min: 4.5,
    use: "the current page on the rail",
  },
  ...["text", "text-3", "accent", "warning", "danger-text"].map((fg) => ({
    fg,
    bg: ["row-current"],
    min: 4.5,
    use: "the open row of a list",
  })),
  // UI components and marks (3:1).
  {
    fg: "control-border",
    bg: surfaces,
    min: 3,
    use: "border of inputs, selects, outlined buttons",
  },
  { fg: "accent", bg: surfaces, min: 3, use: "focus ring, Ready dot" },
  { fg: "warning", bg: surfaces, min: 3, use: "Waiting circle" },
  { fg: "danger", bg: surfaces, min: 3, use: "Error square" },
  { fg: "text-muted", bg: surfaces, min: 3, use: "Draft circle" },
];

/**
 * Not tested at 3:1, on purpose. A container or a button whose name is its
 * text is identified by the text (tested above) and not by its edge, so
 * WCAG 1.4.11 does not ask for the edge; making them 3:1 would turn every
 * card into a box of bright lines, which the design does not have.
 */
export const exempt = [
  "border, border-subtle: card edges and hairlines between rows",
  "track: the empty part of a bar, next to its numbers in text",
  "accent-border, danger-border, danger-btn-border: edge of a notice or of a button that carries its name",
  "accent-soft, accent-soft-2, warning-soft, danger-soft, badge-*-bg, avatar-bg: tints behind text, tested through the text on them",
];

describe("contrast of the Menta tokens", () => {
  for (const [mode, selector] of Object.entries(modes)) {
    it(`reaches the minimum on every pair in the ${mode} mode`, () => {
      const tokens = block(panelCss, selector);
      const failures: string[] = [];
      for (const { fg, bg, min, use } of pairs) {
        for (const name of bg) {
          const [a, b] = [tokens[fg], tokens[name]];
          if (!a || !b) {
            failures.push(`--${fg} or --${name} is missing (${use})`);
            continue;
          }
          const got = ratio(a, b);
          if (got < min) {
            failures.push(
              `${mode}: --${fg} ${a} on --${name} ${b} is ${got.toFixed(2)}:1, needs ${min}:1 (${use})`,
            );
          }
        }
      }
      expect(failures, failures.join("\n")).toEqual([]);
    });
  }

  it("has a light accent that the dark one could not be", () => {
    const light = block(panelCss, modes.light);
    const dark = block(panelCss, modes.dark);
    expect(ratio(dark.accent!, light.surface!)).toBeLessThan(3);
    expect(ratio(light.accent!, light.surface!)).toBeGreaterThan(4.5);
  });
});
