// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useState } from "react";

/** Whether more than `age` milliseconds have passed since a moment. */
export function useOlderThan(since: number, age: number) {
  const [expired, setExpired] = useState(() =>
    Date.now() - since > age ? since : undefined,
  );
  useEffect(() => {
    const timer = setTimeout(
      () => setExpired(since),
      Math.max(0, since + age - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [since, age]);
  return expired === since;
}
