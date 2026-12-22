// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useNavigate } from "react-router";

import type { Schemas } from "@/api/client";
import { DeployButton } from "@/apis/deploy-actions";
import type { Deploy } from "@/apis/use-deploy";
import type { DraftForm } from "@/apis/use-draft-form";
import type { WithdrawFlow } from "@/apis/use-withdraw-flow";
import { WithdrawButton } from "@/apis/withdraw";
import { ActionButton } from "@/session/action-button";

/** The id of the form of Configuration, which Save draft submits. */
export const configurationForm = "api-configuration";

/**
 * Saves the draft. In Configuration it submits that form, so that the checks
 * and the marks on the fields are those of the form; from another tab it takes
 * the person there, where the edits and what is wrong with them are shown.
 */
function SaveDraft({ api, form }: { api: Schemas["Api"]; form: DraftForm }) {
  const navigate = useNavigate();
  return (
    <ActionButton
      action="apis.update"
      variant="outline"
      disabled={
        !form.edit ||
        form.conflict ||
        api.status === "deleting" ||
        form.save.isPending
      }
      onClick={() => {
        const element = document.getElementById(configurationForm);
        if (element instanceof HTMLFormElement) {
          element.requestSubmit();
        } else {
          void navigate({ search: "?tab=configuration" });
        }
      }}
    >
      {form.save.isPending ? "Saving…" : "Save draft"}
    </ActionButton>
  );
}

/** Withdraw, Save draft and Deploy: what is done to the API as a whole. */
export function HeaderActions({
  api,
  form,
  deploy,
  withdraw,
}: {
  api: Schemas["Api"];
  form: DraftForm;
  deploy: Deploy;
  withdraw: WithdrawFlow;
}) {
  return (
    <div role="group" aria-label="Actions" className="flex flex-wrap gap-2.5">
      <WithdrawButton api={api} flow={withdraw} />
      <SaveDraft api={api} form={form} />
      <DeployButton api={api} form={form} deploy={deploy} />
    </div>
  );
}
