// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { fields, type FormValues } from "@/apis/spec-form";

/** Changes to a draft that are not saved yet. */
export interface Edit {
  /** Of the draft the changes started from. */
  baseRevision: string;
  base: FormValues;
  values: FormValues;
}

// In the storage of the tab: it outlives the round trip to the login, which
// unloads the page, and a reload. A draft holds no secrets.
const prefix = "varco-unsaved:";

export function keepEdit(apiName: string, user: string, edit: Edit) {
  try {
    window.sessionStorage.setItem(
      prefix + apiName,
      JSON.stringify({ user, ...edit }),
    );
  } catch {
    // The browser refuses storage: the edit lives only as long as the page.
  }
}

export function forgetEdit(apiName: string) {
  try {
    window.sessionStorage.removeItem(prefix + apiName);
  } catch {
    // Nothing was stored.
  }
}

const isForm = (value: unknown): value is FormValues =>
  typeof value === "object" &&
  value !== null &&
  fields.every(
    (field) => typeof (value as Record<string, unknown>)[field] === "string",
  );

/** The edit of an API kept for a person, never one of somebody else. */
export function keptEdit(apiName: string, user: string): Edit | null {
  try {
    const stored = JSON.parse(
      window.sessionStorage.getItem(prefix + apiName) ?? "null",
    ) as Partial<Edit & { user: string }> | null;
    const { baseRevision, base, values } = stored ?? {};
    return stored?.user === user &&
      typeof baseRevision === "string" &&
      isForm(base) &&
      isForm(values)
      ? { baseRevision, base, values }
      : null;
  } catch {
    return null;
  }
}

export function hasKeptEdits() {
  try {
    return Object.keys(window.sessionStorage).some((key) =>
      key.startsWith(prefix),
    );
  } catch {
    return false;
  }
}
