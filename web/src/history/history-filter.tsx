// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState, type FormEvent } from "react";

import type { HistoryFilter } from "@/api/queries";
import { nameSchema } from "@/api/name";
import { resourceTypeLabels, type ResourceType } from "@/history/entry";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";

const anyType = "";

/**
 * Filters by type and name of a resource. The name is checked here with the
 * rules of names, as the server does, and applied with Enter or the button:
 * a read for each key typed would be for nothing.
 */
export function HistoryFilterForm({
  applied,
  onApply,
}: {
  applied: HistoryFilter;
  onApply: (filter: HistoryFilter) => void;
}) {
  const id = useId();
  const [type, setType] = useState<string>(applied.resourceType ?? anyType);
  const [name, setName] = useState(applied.resourceName ?? "");
  const [problem, setProblem] = useState<string>();

  function submit(event: FormEvent) {
    event.preventDefault();
    const trimmed = name.trim();
    if (trimmed) {
      const checked = nameSchema.safeParse(trimmed);
      if (!checked.success) {
        setProblem(checked.error.issues[0]?.message);
        return;
      }
    }
    setProblem(undefined);
    onApply({
      resourceType: type === anyType ? undefined : (type as ResourceType),
      resourceName: trimmed || undefined,
    });
  }

  function clear() {
    setType(anyType);
    setName("");
    setProblem(undefined);
    onApply({});
  }

  const filtered = applied.resourceType || applied.resourceName;
  const errorId = `${id}-name-error`;
  return (
    <form
      onSubmit={submit}
      aria-label="Filter the history"
      className="flex flex-wrap items-start gap-3"
    >
      <div className="flex flex-col gap-1">
        <label htmlFor={`${id}-type`} className="text-[13px] font-medium">
          Resource type
        </label>
        <NativeSelect
          id={`${id}-type`}
          value={type}
          onChange={(event) => setType(event.target.value)}
          className="w-40"
        >
          <option value={anyType}>Any type</option>
          {Object.entries(resourceTypeLabels).map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </NativeSelect>
      </div>
      <div className="flex min-w-48 flex-1 flex-col gap-1 sm:max-w-xs">
        <label htmlFor={`${id}-name`} className="text-[13px] font-medium">
          Resource name
        </label>
        <Input
          id={`${id}-name`}
          value={name}
          onChange={(event) => setName(event.target.value)}
          autoComplete="off"
          spellCheck={false}
          aria-invalid={problem ? true : undefined}
          aria-describedby={`${id}-name-help${problem ? ` ${errorId}` : ""}`}
          className="bg-card"
        />
        {problem && (
          <p id={errorId} role="alert" className="text-[13px] text-destructive">
            {problem}
          </p>
        )}
        <p id={`${id}-name-help`} className="text-[13px] text-muted-foreground">
          The whole name, as it shows in the list.
        </p>
      </div>
      <div className="flex gap-2 sm:pt-6">
        <Button type="submit" variant="outline">
          Filter
        </Button>
        {(filtered || type !== anyType || name) && (
          <Button type="button" variant="ghost" onClick={clear}>
            Clear
          </Button>
        )}
      </div>
    </form>
  );
}
