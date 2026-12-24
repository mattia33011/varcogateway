// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { useChosenEnvironment } from "@/environments/use-environments";
import { NativeSelect } from "@/components/ui/native-select";

/** Narrows a list to one environment. Nothing where there are none. */
export function EnvironmentFilter({
  filter: { environments, chosen, choose },
}: {
  filter: ReturnType<typeof useChosenEnvironment>;
}) {
  return environments.length > 0 ? (
    <NativeSelect
      aria-label="Environment"
      value={chosen}
      onChange={(event) => choose(event.target.value)}
    >
      <option value="">All environments</option>
      {environments.map((name) => (
        <option key={name} value={name}>
          {name}
        </option>
      ))}
    </NativeSelect>
  ) : null;
}
