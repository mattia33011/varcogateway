// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useMutation } from "@tanstack/react-query";

import { api, body } from "@/api/client";
import { inTime } from "@/api/queries";
import { useWrites } from "@/apis/writes";

/**
 * Deploy and discard. Both carry the revision of the draft that was on screen:
 * what changed since is refused, not deployed or thrown away unseen.
 */
export function useDeploy(apiName: string) {
  const writes = useWrites(apiName);
  const params = { path: { apiName } };

  const options = (path: "deploy" | "discard-changes") => ({
    mutationFn: (draftRevision: string) =>
      inTime(new AbortController().signal, async (signal) =>
        body(
          await api.POST(`/apis/{apiName}/${path}`, {
            params,
            body: { draftRevision },
            signal,
          }),
        ),
      ),
    onSuccess: writes.store,
    onError: () => writes.reread(),
  });

  const deploy = useMutation(options("deploy"));
  const discard = useMutation(options("discard-changes"));
  return {
    deploy,
    discard,
    pending: deploy.isPending || discard.isPending,
    run(action: "deploy" | "discard", draftRevision: string) {
      if (deploy.isPending || discard.isPending) {
        return;
      }
      deploy.reset();
      discard.reset();
      (action === "deploy" ? deploy : discard).mutate(draftRevision);
    },
  };
}

export type Deploy = ReturnType<typeof useDeploy>;
