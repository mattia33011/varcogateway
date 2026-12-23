// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { ListSummary } from "@/apis/list-summary";
import { lookOf, needsYou } from "@/apis/list";
import { apiTotals, foreignPolicies } from "@/apis/summary";
import { ListHome, Need, Needs } from "@/components/list-pane";

type Api = Schemas["ApiSummary"];

/** How many work, in a sentence. An old answer does not say what works. */
function headline(apis: Api[], outdated: boolean) {
  const { ready, total } = apiTotals(apis);
  if (total === 0) {
    return outdated ? "No APIs at the last read." : "No APIs yet.";
  }
  if (outdated) {
    return "What works now is not known.";
  }
  if (ready === total) {
    return total === 1 ? "Your API is ready." : `All ${total} APIs are ready.`;
  }
  return `${ready} of ${total} ${total === 1 ? "API is" : "APIs are"} ready.`;
}

/** Why an API needs a person, in the words of the server. */
function Why({ api }: { api: Api }) {
  const [foreign] = foreignPolicies([api]);
  if (foreign) {
    return (
      <>
        {foreign.policy ? (
          <>
            The policy{" "}
            <code className="text-code-strong">{foreign.policy}</code> of others
            prevails over its protection.
          </>
        ) : (
          <>
            A policy of others prevails over its protection. {foreign.message}
          </>
        )}{" "}
        Varco removed its own route and did not change the policy.
      </>
    );
  }
  const words = [api.reason?.message, ...api.warnings.map((w) => w.message)]
    .filter(Boolean)
    .join(" ");
  return <>{words || "The cluster gave no cause."}</>;
}

/** Next to the list while no API is open: what needs a person, and the totals. */
export function ApisHome({
  apis,
  outdated,
}: {
  apis: Api[];
  outdated: boolean;
}) {
  const waiting = apis.filter(needsYou);
  return (
    <ListHome title={headline(apis, outdated)}>
      {waiting.length > 0 && (
        <Needs outdated={outdated}>
          {waiting.map((api) => {
            const { gate, word } = lookOf(api, outdated);
            return (
              <Need
                key={api.name}
                to={`/apis/${api.name}`}
                gate={gate}
                name={api.name}
                word={word.toLowerCase()}
              >
                <Why api={api} />
              </Need>
            );
          })}
        </Needs>
      )}
      <ListSummary apis={apis} />
    </ListHome>
  );
}
