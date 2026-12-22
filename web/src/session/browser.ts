// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

/** Navigations that leave the panel. An object, so that tests can watch them. */
export const browser = {
  /** Loads another page, without leaving the current one in the history. */
  replace(url: string) {
    window.location.replace(url);
  },
};
