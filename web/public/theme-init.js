/* global window, document */
// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0
// Sets the theme of the panel before the first paint, so that a person who
// chose light or dark (or whose system is light) does not see a flash of the
// other. A file of its own, not an inline script: it also runs under a
// Content-Security-Policy of script-src 'self'. Keep the logic in step with
// src/components/theme-provider.tsx (the same storage key and values).
(function () {
  var choice = null;
  try {
    choice = window.localStorage.getItem("varco-theme");
  } catch {
    // Storage refused: the system decides.
  }
  var dark =
    choice === "dark" ||
    (choice !== "light" &&
      window.matchMedia("(prefers-color-scheme: dark)").matches);
  var root = document.documentElement;
  root.dataset.theme = dark ? "menta" : "menta-light";
  root.style.colorScheme = dark ? "dark" : "light";
})();
