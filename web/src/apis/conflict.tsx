// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { Differences } from "@/apis/differences";
import { changedFields, toForm } from "@/apis/spec-form";
import type { DraftForm } from "@/apis/use-draft-form";
import { Button } from "@/components/ui/button";

/** Both sides of a draft that changed while it was being edited. */
export function Conflict({
  api,
  form,
}: {
  api: Schemas["Api"];
  form: DraftForm;
}) {
  const { edit } = form;
  if (!form.conflict || !edit) {
    return null;
  }
  const saved = toForm(api.draft);
  const mine = changedFields(edit.base, edit.values);
  const theirs = changedFields(edit.base, saved);
  const involved = [...new Set([...theirs, ...mine])];
  const both = mine.some((field) => theirs.includes(field));
  return (
    <section
      role="alert"
      aria-label="The draft changed elsewhere"
      className="overflow-hidden rounded-lg border [--row-x:1.25rem] border-warning/50 bg-card"
    >
      <div className="bg-warning-soft px-5 py-4">
        <h2 className="font-medium">The draft changed elsewhere</h2>
        <p className="mt-1 text-[13px] text-pretty">
          It was saved again after you started editing. Nothing of yours was
          saved or lost. Choose how to continue.
        </p>
      </div>
      <Differences
        label="Conflicting changes"
        fields={involved}
        columns={[
          { title: "When you started", values: edit.base },
          { title: "Saved now", values: saved },
          { title: "Yours", values: edit.values },
        ]}
      />
      <div className="flex flex-wrap items-center justify-between gap-3 border-t px-5 py-3">
        <p className="min-w-0 text-[13px] text-pretty text-muted-foreground">
          Keeping your changes puts them on top of the saved draft
          {both ? ", also where both changed the same setting" : ""}. Review the
          result, then save.
        </p>
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" size="sm" onClick={form.undo}>
            Use the saved draft
          </Button>
          <Button size="sm" onClick={form.keepMine}>
            Keep my changes
          </Button>
        </div>
      </div>
    </section>
  );
}
