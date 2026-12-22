// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { z } from "zod";

// The rules of the `Name` schema of the contract, which APIs and consumers
// share.
export const namePattern = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;
export const nameMaxLength = 63;

export const nameSchema = z
  .string()
  .trim()
  .min(1, { error: "Enter a name.", abort: true })
  .max(nameMaxLength, {
    error: `Use at most ${nameMaxLength} characters.`,
    abort: true,
  })
  .regex(
    namePattern,
    "Use lowercase letters, digits and hyphens, starting and ending with a letter or digit.",
  );
