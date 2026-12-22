// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { DeleteApi } from "@/apis/delete-api";
import { YamlView } from "@/apis/yaml-view";

export function Advanced({
  api,
  gone,
}: {
  api: Schemas["Api"];
  gone: boolean;
}) {
  return (
    <>
      <YamlView api={api} />
      <DeleteApi api={api} gone={gone} />
    </>
  );
}
