// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

/** The top of the axis: a round number, whose half is one too. */
export function topOf(highest: number) {
  if (highest <= 2) {
    return 2;
  }
  const power = 10 ** Math.floor(Math.log10(highest));
  const top = [1, 2, 4, 6, 8, 10].find((times) => times * power >= highest)!;
  return top * power;
}
