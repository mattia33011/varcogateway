// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

import { Gate } from "@/components/gate";
import { Page } from "@/components/page";
import { Button } from "@/components/ui/button";

export function NotFoundPage() {
  return (
    <Page
      title="Page not found"
      description="There is nothing at this address."
    >
      <Gate kind="draft" className="size-32 md:size-44" />
      <Button asChild className="self-start">
        <Link to="/apis">Go to APIs</Link>
      </Button>
    </Page>
  );
}
