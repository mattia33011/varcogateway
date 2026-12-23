// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

/**
 * The value of a Key on its way from the window that shows it once to the test
 * request. It is held here, in the memory of the page, and not in the address or
 * in the state of the navigation, which the browser stores. It is given once,
 * and forgotten in any case after a moment.
 */
let handed: { apiName: string; value: string } | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;

export function forgetKey() {
  clearTimeout(timer);
  handed = undefined;
}

export function handKey(apiName: string, value: string) {
  forgetKey();
  handed = { apiName, value };
  timer = setTimeout(forgetKey, 10_000);
}

export const handedKey = (apiName: string) =>
  handed?.apiName === apiName ? handed.value : "";
