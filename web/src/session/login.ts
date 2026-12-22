// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { browser } from "@/session/browser";
import { departure } from "@/session/departure";

const attemptKey = "varco-login-attempt";
/** A second 401 this soon means that the login did not give a session. */
const attemptWindow = 60_000;

/** Where signing out ends. It is outside the panel and asks nothing. */
export const signedOutPath = "/signed-out";

/** The address to come back to after a login: a path of the panel, or "/". */
export function safeReturnTo(path: string) {
  // Browsers drop tabs and newlines and read backslashes as slashes, which
  // could turn a path into the address of another host.
  if (!path.startsWith("/") || /^\/\/|[\\\p{Cc}]/u.test(path)) {
    return "/";
  }
  // Resolved only to normalise dot segments.
  const { pathname } = new URL(path, "http://panel.invalid");
  const outside =
    pathname.startsWith("//") ||
    /^\/(auth|api)(\/|$)/.test(pathname) ||
    pathname === signedOutPath;
  return outside ? "/" : path;
}

export const loginUrl = (returnTo: string) =>
  `/auth/login?returnTo=${encodeURIComponent(safeReturnTo(returnTo))}`;

/** False when there was an attempt a moment ago, or none can be remembered. */
function recordAttempt() {
  try {
    const now = Date.now();
    const last = Number(window.sessionStorage.getItem(attemptKey) ?? 0);
    if (now - last < attemptWindow) {
      return false;
    }
    window.sessionStorage.setItem(attemptKey, String(now));
    return true;
  } catch {
    // The browser refuses storage: a loop could not be noticed.
    return false;
  }
}

export type SignIn = "redirecting" | "required";

/**
 * Answers a missing session: goes to the login, unless that has just been
 * tried, in which case the person has to ask for it.
 */
export function startLogin(returnTo: string): SignIn {
  if (!recordAttempt()) {
    return "required";
  }
  departure.expected = true;
  browser.replace(loginUrl(returnTo));
  return "redirecting";
}
