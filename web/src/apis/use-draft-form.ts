// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useState } from "react";
import { useMutation } from "@tanstack/react-query";

import { api, body, type Schemas } from "@/api/client";
import { inTime } from "@/api/queries";
import { forgetEdit, keepEdit, keptEdit, type Edit } from "@/apis/kept-edits";
import {
  rebase,
  sameSpec,
  sameValues,
  toForm,
  toSpec,
  type FormValues,
} from "@/apis/spec-form";
import { useWrites } from "@/apis/writes";

/**
 * Nothing, once the edit is back where it started. Not while the draft has
 * changed meanwhile: the fields would jump to it under the person's hands.
 */
const edited = (edit: Edit, revision: string) =>
  edit.baseRevision === revision && sameValues(edit.values, edit.base)
    ? null
    : edit;

/**
 * The draft as it is being edited. Without changes the fields follow every new
 * reading of the API; from the first change on they are left alone, and a draft
 * that changes elsewhere is reported as a conflict.
 */
export function useDraftForm(
  apiName: string,
  current: Schemas["Api"] | undefined,
  user: string,
) {
  const [stored, setEdit] = useState(() => keptEdit(apiName, user));
  const [restored, setRestored] = useState(() => stored !== null);
  const server = current && toForm(current.draft);
  const moved =
    stored !== null &&
    current !== undefined &&
    stored.baseRevision !== current.draftRevision;
  // The saved draft already says what was being typed, as after a save whose
  // answer was lost: nothing is left to save.
  const settled = moved && server && sameSpec(stored.values, server);
  if (settled) {
    setEdit(null);
  }
  const edit = settled ? null : stored;
  // Once nothing is left of what was restored, later edits are new ones.
  if (restored && !edit) {
    setRestored(false);
  }
  const values = edit?.values ?? server;

  useEffect(() => {
    if (edit) {
      keepEdit(apiName, user, edit);
    } else if (keptEdit(apiName, user)) {
      // Only one's own: another account may have left edits in this tab.
      forgetEdit(apiName);
    }
  }, [apiName, user, edit]);

  const writes = useWrites(apiName);
  const save = useMutation({
    mutationFn: ({ baseRevision, values }: Edit) =>
      inTime(new AbortController().signal, async (signal) =>
        body(
          await api.PUT("/apis/{apiName}/draft", {
            params: { path: { apiName } },
            body: { draftRevision: baseRevision, draft: toSpec(values) },
            signal,
          }),
        ),
      ),
    onSuccess: async (saved) => {
      // Also when the page has been left meanwhile.
      forgetEdit(apiName);
      await writes.store(saved);
      setEdit(null);
    },
    onError: () => writes.reread(),
  });

  const undo = () => {
    save.reset();
    setEdit(null);
  };

  return {
    values,
    /** Present while there is something that is not saved. */
    edit,
    /** The edit comes from before a reload or a login. */
    restored,
    /** The draft changed since the edit started. */
    conflict: edit !== null && moved,
    save,
    change: (patch: Partial<FormValues>) => {
      if (!current || !server) {
        return;
      }
      save.reset();
      setEdit((previous) => {
        const start = previous ?? {
          baseRevision: current.draftRevision,
          base: server,
          values: server,
        };
        const values = { ...start.values, ...patch };
        return edited({ ...start, values }, current.draftRevision);
      });
    },
    submit: () => {
      if (edit && !moved && !save.isPending) {
        save.mutate(edit);
      }
    },
    /** Carries the edit over to the draft that is saved now. */
    keepMine: () => {
      if (edit && current && server) {
        save.reset();
        setEdit(
          edited(
            {
              baseRevision: current.draftRevision,
              base: server,
              values: rebase(edit.base, edit.values, server),
            },
            current.draftRevision,
          ),
        );
      }
    },
    undo,
  };
}

export type DraftForm = ReturnType<typeof useDraftForm>;
