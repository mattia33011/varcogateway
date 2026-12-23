// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useRef, useState } from "react";
import { useNavigate } from "react-router";

import { api as client, body, type Schemas } from "@/api/client";
import { NameApiForm } from "@/apis/create-api";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { ActionButton } from "@/session/action-button";

/**
 * Makes a new draft from what is saved of an API, after asking for its name. It
 * opens on its settings, where the path prefix is still to be chosen.
 */
export function DuplicateApi({
  api,
  unsaved,
}: {
  api: Schemas["Api"];
  /** There are edits that are not saved, so they would not be copied. */
  unsaved: boolean;
}) {
  const [open, setOpen] = useState(false);
  const created = useRef(false);
  const navigate = useNavigate();
  const held =
    api.status === "deleting"
      ? "The API is being deleted."
      : unsaved
        ? "Save or undo your edits first."
        : undefined;
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <ActionButton
          action="apis.create"
          variant="ghost"
          disabled={held !== undefined}
          reason={held}
        >
          Duplicate
        </ActionButton>
      </DialogTrigger>
      <DialogContent
        onCloseAutoFocus={(event) => {
          // The page of the new API takes the focus, not this button.
          if (created.current) {
            created.current = false;
            event.preventDefault();
          }
        }}
      >
        <DialogHeader>
          <DialogTitle>Duplicate {api.name}</DialogTitle>
          <DialogDescription>
            Creates a draft with the saved settings of {api.name}. You choose
            its path prefix. It is Protected, and Accesses are not copied.
          </DialogDescription>
        </DialogHeader>
        <NameApiForm
          placeholder={`${api.name}-v2`}
          create={async (name) =>
            body(
              await client.POST("/apis/{apiName}/duplicate", {
                params: { path: { apiName: api.name } },
                body: { name },
              }),
            )
          }
          onCreated={({ name }) => {
            created.current = true;
            setOpen(false);
            void navigate(`/apis/${name}?tab=configuration`, {
              state: {
                field: "pathPrefix",
                fromPublic: api.draft.protection === "public",
              },
            });
          }}
        />
      </DialogContent>
    </Dialog>
  );
}
