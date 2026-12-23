// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { z } from "zod";

/** The reminder on a Key: it is not secret. */
export const noteSchema = z
  .string()
  .max(200, { error: "Use at most 200 characters." });
