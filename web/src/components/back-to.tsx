// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

/** The way back to a list, only where the list is not next to the page. */
export const BackTo = ({ to, children }: { to: string; children: string }) => (
  <nav aria-label="Breadcrumb" className="mb-1.5 text-sm text-text-3 lg:hidden">
    <Link
      to={to}
      className="inline-flex min-h-11 items-center gap-1 underline-offset-4 hover:text-foreground hover:underline"
    >
      <span aria-hidden>← </span>
      {children}
    </Link>
  </nav>
);
