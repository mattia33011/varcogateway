// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { deployLabel, useHeldBack, type Held } from "@/apis/held-back";
import { ActionButton } from "@/session/action-button";

const nothing = "There are no pending changes to deploy.";

/** The one Deploy button of the screen, in the header of the page. */
export function DeployButton(props: Held) {
  const { api, deploy } = props;
  const held = useHeldBack(props);
  const idle =
    api.deployed && !api.pendingChanges && api.status !== "error"
      ? nothing
      : undefined;
  const reason = held.deploy ?? idle;
  return (
    <ActionButton
      action="apis.deploy"
      disabled={reason !== undefined}
      reason={reason}
      onClick={() => deploy.run("deploy", api.draftRevision)}
    >
      {deploy.deploy.isPending ? "Deploying…" : deployLabel(api)}
    </ActionButton>
  );
}
