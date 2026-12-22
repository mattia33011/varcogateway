// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { setupServer } from "msw/node";

/** Each test chooses its handlers with `server.use`. */
export const server = setupServer();
