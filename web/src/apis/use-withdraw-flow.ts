// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState } from "react";

import { useRestoreFocus } from "@/components/use-restore-focus";
import { useWithdraw } from "@/apis/use-withdraw";

/** Withdraw as the screen holds it: the request and the question before it. */
export function useWithdrawFlow(apiName: string) {
  const withdraw = useWithdraw(apiName);
  const [asking, setAsking] = useState(false);
  return { withdraw, asking, setAsking, focus: useRestoreFocus() };
}

export type WithdrawFlow = ReturnType<typeof useWithdrawFlow>;
