// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import {
  useCallback,
  useLayoutEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";

import { ThemeContext, menta, themes, type Theme } from "@/components/theme";

const storageKey = "varco-theme";
const darkQuery = "(prefers-color-scheme: dark)";

// Storage can be refused by the browser: the choice then lasts until a reload.
function storedTheme(): Theme {
  try {
    const value = window.localStorage.getItem(storageKey);
    return themes.find((theme) => theme === value) ?? "system";
  } catch {
    return "system";
  }
}

function storeTheme(theme: Theme) {
  try {
    window.localStorage.setItem(storageKey, theme);
  } catch {
    // See storedTheme.
  }
}

function watchSystem(onChange: () => void) {
  const media = window.matchMedia(darkQuery);
  media.addEventListener("change", onChange);
  return () => media.removeEventListener("change", onChange);
}

const systemIsDark = () => window.matchMedia(darkQuery).matches;

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setState] = useState(storedTheme);
  const systemDark = useSyncExternalStore(watchSystem, systemIsDark);
  const dark = theme === "dark" || (theme === "system" && systemDark);

  useLayoutEffect(() => {
    document.documentElement.dataset.theme = dark ? menta.dark : menta.light;
    document.documentElement.style.colorScheme = dark ? "dark" : "light";
  }, [dark]);

  const setTheme = useCallback((next: Theme) => {
    storeTheme(next);
    setState(next);
  }, []);
  const value = useMemo(() => ({ theme, setTheme }), [theme, setTheme]);

  return <ThemeContext value={value}>{children}</ThemeContext>;
}
