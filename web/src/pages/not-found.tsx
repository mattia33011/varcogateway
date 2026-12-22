// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

import { EmptyState, Page } from "@/components/page";
import { Button } from "@/components/ui/button";

export function NotFoundPage() {
  return (
    <Page title="Page not found">
      <EmptyState title="There is nothing at this address">
        <Button asChild variant="outline" className="mt-4 text-foreground">
          <Link to="/apis">Go to APIs</Link>
        </Button>
      </EmptyState>
    </Page>
  );
}
