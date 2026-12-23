// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId } from "react";

import { daysLabel, lastDay, today, type Lifetime } from "@/consumers/expiry";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";

/** How long a Key lasts: some usual lengths, or a date. */
export function ExpiryField({
  label = "Expiry",
  value,
  onChange,
  days,
  none,
  latest,
  problem,
  help,
  disabled,
}: {
  label?: string;
  value: Lifetime;
  onChange: (value: Lifetime) => void;
  /** The lengths to offer, in days. */
  days: number[];
  /** The words for no expiry, when that can be chosen. */
  none?: string | undefined;
  /** No later moment can be chosen. */
  latest?: number | undefined;
  problem?: string | undefined;
  help?: string | undefined;
  disabled?: boolean | undefined;
}) {
  const id = useId();
  const described = [problem && `${id}-error`, `${id}-help`]
    .filter(Boolean)
    .join(" ");
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={id} className="text-[13px] font-medium">
        {label}
      </label>
      <NativeSelect
        id={id}
        value={value.choice}
        disabled={disabled}
        aria-describedby={help ? `${id}-help` : undefined}
        onChange={(event) => onChange({ ...value, choice: event.target.value })}
      >
        {none && <option value="none">{none}</option>}
        {days.map((count) => (
          <option key={count} value={count}>
            {daysLabel(count)}
          </option>
        ))}
        <option value="date">On a date</option>
      </NativeSelect>
      {value.choice === "date" && (
        <Input
          type="date"
          aria-label={`${label}, date`}
          value={value.date}
          min={today()}
          max={latest === undefined ? undefined : lastDay(latest)}
          disabled={disabled}
          aria-invalid={problem ? true : undefined}
          aria-describedby={described || undefined}
          onChange={(event) => onChange({ ...value, date: event.target.value })}
        />
      )}
      {problem && (
        <p
          id={`${id}-error`}
          role="alert"
          className="text-[13px] text-destructive"
        >
          {problem}
        </p>
      )}
      {(help || value.choice === "date") && (
        <p id={`${id}-help`} className="text-[13px] text-muted-foreground">
          {help}
          {value.choice === "date" &&
            " It works until the end of that day, in your time zone."}
        </p>
      )}
    </div>
  );
}
