// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

/**
 * A value to imitate, on the last line of the hint of a field. Not in the field: there it
 * looks like something already typed, and goes away when it would help.
 */
export function Example({ children }: { children: string }) {
  return (
    <span className="block">
      Example: <code className="text-foreground wrap-anywhere">{children}</code>
    </span>
  );
}
