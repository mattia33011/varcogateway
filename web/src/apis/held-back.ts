// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import type { Deploy } from "@/apis/use-deploy";
import type { DraftForm } from "@/apis/use-draft-form";

export interface Held {
  api: Schemas["Api"];
  form: DraftForm;
  deploy: Deploy;
}

/** What holds back a deploy or a discard asked for from this screen, and why. */
export function useHeldBack({ api, form, deploy }: Held) {
  const deleting = api.status === "deleting";
  const busy = deleting
    ? "The API is being deleted."
    : deploy.pending
      ? "A deploy or a discard is under way."
      : form.edit !== null
        ? "Save or undo your edits first."
        : undefined;
  return {
    discard: busy,
    deploy:
      busy ??
      (api.deployBlockers.length > 0
        ? "Fix what the deploy checks list first."
        : undefined),
  };
}

/**
 * What the Deploy button is for: the first deploy, the changes waiting in the
 * draft, or trying again what failed. A deployed API with nothing pending and
 * no failure has nothing to deploy.
 */
export function deployLabel(api: Schemas["Api"]) {
  if (!api.deployed) {
    return "Deploy";
  }
  if (api.pendingChanges) {
    return "Deploy changes";
  }
  return api.status === "error" ? "Retry deploy" : "Deploy";
}
