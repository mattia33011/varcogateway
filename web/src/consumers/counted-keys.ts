// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

/**
 * The Keys that the limit counts: those not revoked and not being revoked, so
 * that a new Key can be made before the old one is revoked.
 */
export const countedKeys = (consumer: Schemas["Consumer"]) =>
  consumer.keys.filter(({ status }) => status !== "revoking").length;
