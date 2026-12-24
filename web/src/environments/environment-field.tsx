// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId } from "react";

import { NativeSelect } from "@/components/ui/native-select";

/** The environment whose APIs a new Key opens. */
export function EnvironmentField({
  environments,
  value,
  onChange,
  empty,
  problem,
  disabled,
}: {
  environments: string[];
  value: string;
  onChange: (value: string) => void;
  /** What no choice means. */
  empty: string;
  problem?: string | undefined;
  disabled: boolean;
}) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={id} className="text-[13px] font-medium">
        Environment
      </label>
      <NativeSelect
        id={id}
        value={value}
        disabled={disabled}
        aria-invalid={problem ? true : undefined}
        aria-describedby={`${id}-help${problem ? ` ${id}-error` : ""}`}
        onChange={(event) => onChange(event.target.value)}
      >
        <option value="">{empty}</option>
        {environments.map((name) => (
          <option key={name} value={name}>
            {name}
          </option>
        ))}
      </NativeSelect>
      {problem && (
        <p
          id={`${id}-error`}
          role="alert"
          className="text-[13px] text-destructive"
        >
          {problem}
        </p>
      )}
      <p id={`${id}-help`} className="text-[13px] text-muted-foreground">
        The Key opens only the APIs of this environment. It cannot be changed
        later.
      </p>
    </div>
  );
}
