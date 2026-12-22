// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { createContext, useContext } from "react";

export const themes = ["light", "dark", "system"] as const;
export type Theme = (typeof themes)[number];

/**
 * The data-theme of <html> for each look: the Menta tokens of the design (dark)
 * and the light ones. public/theme-init.js sets the same values before the
 * panel loads, from the same stored choice.
 */
export const menta = { dark: "menta", light: "menta-light" } as const;

export const ThemeContext = createContext<{
  theme: Theme;
  setTheme: (theme: Theme) => void;
} | null>(null);

export function useTheme() {
  const context = useContext(ThemeContext);
  if (!context) {
    throw new Error("useTheme must be used within a ThemeProvider.");
  }
  return context;
}
