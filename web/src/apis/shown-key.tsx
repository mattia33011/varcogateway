// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState } from "react";
import { useQueries } from "@tanstack/react-query";
import { useNavigate } from "react-router";

import type { Schemas } from "@/api/client";
import { apiQuery } from "@/api/queries";
import { callAddress, callExample } from "@/apis/call-example";
import { handKey } from "@/apis/handed-key";
import { OneTimeKey } from "@/components/one-time-key";
import { Button } from "@/components/ui/button";
import {
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { NativeSelect } from "@/components/ui/native-select";
import { atMoment } from "@/hooks/dates";
import { useCan } from "@/session/permissions";

type Copied = "key" | "example" | "failed" | undefined;

/**
 * The API an example call is for. From an API page it is that API. From a
 * Consumer page it is one of the APIs the Consumer has an Access to, read for
 * the occasion: the first deployed one, or the one the person picks.
 */
function useCallTarget(
  api: Schemas["Api"] | undefined,
  apiNames: string[] | undefined,
  /** The only one whose APIs the Key opens. */
  environment: string | undefined,
) {
  const reads = useQueries({
    queries: (api ? [] : (apiNames ?? [])).map(apiQuery),
  });
  const [picked, pick] = useState<string>();
  const known = reads.flatMap(({ data }) =>
    data && (!environment || data.environment === environment) ? [data] : [],
  );
  const target =
    api ??
    known.find(({ name }) => name === picked) ??
    known.find(({ deployed }) => deployed) ??
    known[0];
  return { target, known, pick };
}

/**
 * The value of a Key, once. It lives in the state of this component and
 * nowhere else: not in the address, the storage, the cache, a log or an error.
 * The dialog that holds it unmounts it when it closes.
 */
export function ShownKey({
  created,
  api,
  apiNames,
  onDone,
  replaced,
}: {
  created: Schemas["KeyCreated"];
  api: Schemas["Api"] | undefined;
  apiNames: string[] | undefined;
  onDone: () => void;
  /** The prefix of the Key that this one takes the place of. */
  replaced?: string;
}) {
  const navigate = useNavigate();
  const canTest = useCan("apis.test");
  const [copied, setCopied] = useState<Copied>();
  const { target, known, pick } = useCallTarget(
    api,
    apiNames,
    created.key.environment,
  );
  const pickerId = useId();
  const { address, deployed } = callAddress(target);
  // Not the Key itself: a pasted command stays in the history of the shell.
  const example = callExample(address, "$VARCO_KEY");

  async function copy(text: string, what: "key" | "example") {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(what);
    } catch {
      setCopied("failed");
    }
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>Key of {created.consumerName}</DialogTitle>
        <DialogDescription>
          Key {created.key.prefix}… was created
          {replaced && ` in the place of ${replaced}…`}.
          {created.key.expiresAt &&
            ` It stops working on ${atMoment(created.key.expiresAt)}.`}
        </DialogDescription>
      </DialogHeader>
      {created.oldKeyEnd === "failed" && (
        <p
          role="alert"
          className="rounded-lg border border-warning/50 bg-warning-soft px-3 py-2.5 text-[13px] text-pretty"
        >
          The end of the old Key could not be set: both Keys work. Set its
          expiry, or revoke it, once the application has moved.
        </p>
      )}
      <OneTimeKey
        value={created.value}
        copied={copied === "key"}
        message={
          copied === "key"
            ? "Key copied."
            : copied === "failed"
              ? "The browser did not allow copying: select the text and copy it by hand."
              : ""
        }
        onCopy={() => void copy(created.value, "key")}
      />
      <p className="text-[13px] text-muted-foreground">
        Escape and a click outside do not close this window: choose Done when
        you have copied the key.
      </p>
      <div className="flex flex-col gap-1.5">
        <span className="text-[13px] font-medium">Example call</span>
        {known.length > 1 && (
          <div className="flex items-center gap-2 text-[13px]">
            <label htmlFor={pickerId} className="text-muted-foreground">
              For the API
            </label>
            <NativeSelect
              id={pickerId}
              value={target?.name}
              onChange={(event) => pick(event.target.value)}
              className="h-9 w-auto text-[13px]"
            >
              {known.map(({ name }) => (
                <option key={name} value={name}>
                  {name}
                </option>
              ))}
            </NativeSelect>
          </div>
        )}
        <pre
          tabIndex={0}
          aria-label="Example call"
          className="overflow-auto rounded-md border bg-code px-3 py-2 font-mono text-[12.5px]"
        >
          {example}
        </pre>
        <p className="text-[13px] text-pretty text-muted-foreground">
          Put the Key in the variable <code>VARCO_KEY</code> first. The example
          does not hold it, so that it does not stay in the history of the
          shell.
        </p>
        {!deployed && (
          <p className="text-[13px] text-muted-foreground">
            This API is not deployed: it answers once you deploy it.
          </p>
        )}
        {target?.deployedSpec?.protection === "public" && (
          <p className="text-[13px] text-muted-foreground">
            This API is public: it answers without a key.
          </p>
        )}
      </div>
      <p role="status" className="sr-only">
        {copied === "example" && "Example copied."}
      </p>
      <DialogFooter>
        <Button
          type="button"
          variant="outline"
          onClick={() => void copy(example, "example")}
        >
          {copied === "example" ? "Example copied" : "Copy example"}
        </Button>
        {target?.deployed &&
          target.deployedSpec?.protection === "protected" &&
          canTest && (
            <Button
              type="button"
              variant="outline"
              onClick={() => {
                handKey(target.name, created.value);
                onDone();
                void navigate(`/apis/${target.name}?tab=test`);
              }}
            >
              Try it
            </Button>
          )}
        <Button type="button" onClick={onDone}>
          Done
        </Button>
      </DialogFooter>
    </>
  );
}
