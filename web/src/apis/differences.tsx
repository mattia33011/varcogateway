// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describeValue, fieldLabels, type Field } from "@/apis/spec-form";
import type { FormValues } from "@/apis/spec-form";

/** The fields that differ, one row each, with a value from every column. */
export function Differences({
  label,
  fields,
  columns,
}: {
  label: string;
  fields: Field[];
  columns: { title: string; values: FormValues }[];
}) {
  return (
    <div className="overflow-x-auto border-t">
      <table aria-label={label} className="w-full text-left text-[13px]">
        <thead>
          <tr className="text-muted-foreground max-sm:sr-only">
            <th
              scope="col"
              className="px-(--row-x,0px) not-first:pl-4 not-last:pr-4 py-2 font-normal"
            >
              Setting
            </th>
            {columns.map((column) => (
              <th
                key={column.title}
                scope="col"
                className="px-(--row-x,0px) not-first:pl-4 not-last:pr-4 py-2 font-normal"
              >
                {column.title}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {fields.map((field) => (
            <tr key={field} className="border-t max-sm:block max-sm:py-2">
              <th
                scope="row"
                className="px-(--row-x,0px) not-first:pl-4 not-last:pr-4 py-2.5 font-normal text-muted-foreground max-sm:block max-sm:py-0.5"
              >
                {fieldLabels[field]}
              </th>
              {columns.map((column) => (
                <td
                  key={column.title}
                  className="px-(--row-x,0px) not-first:pl-4 not-last:pr-4 py-2.5 font-mono text-[12.5px] break-all max-sm:block max-sm:py-0.5"
                >
                  <span className="font-sans text-muted-foreground sm:hidden">
                    {column.title}:{" "}
                  </span>
                  {describeValue(column.values, field)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
