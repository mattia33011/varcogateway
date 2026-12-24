// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { ReasonDetails } from "@/apis/reasons";
import {
  ListGroup,
  ListHome,
  ListMessage,
  ListOutdated,
  ListPending,
  ListRow,
  ListSearch,
  Need,
  Needs,
  NoMatch,
} from "@/components/list-pane";
import { Removed } from "@/components/removed";
import {
  briefOf,
  expiryRemark,
  lookOf,
  needsYou,
  selectConsumers,
} from "@/consumers/look";
import type { useConsumerList } from "@/consumers/use-consumers";

type Consumer = Schemas["Consumer"];

/** The Consumers, always at hand: first what needs a person, then the rest. */
export function ConsumerListContent({
  list,
  search,
  onSearch,
  current,
}: {
  list: ReturnType<typeof useConsumerList>;
  search: string;
  onSearch: (search: string) => void;
  /** The Consumer open next to the list. */
  current: string | undefined;
}) {
  const { consumers, error, failed, outdated, refetch } = list;
  if (!consumers) {
    return <ListPending what="Consumers" error={error} onRetry={refetch} />;
  }
  const found = selectConsumers(consumers, search, outdated);
  const groups = [
    { title: "Needs you", items: found.filter(needsYou) },
    {
      title: "Working, and new",
      items: found.filter((consumer) => !needsYou(consumer)),
    },
  ];
  return (
    <>
      <Removed what="Consumer" present={consumers} />
      {outdated && (
        <ListOutdated error={failed ? error : null} onRetry={refetch} />
      )}
      {consumers.length > 0 && (
        <ListSearch
          label="Find by name, owner or API"
          value={search}
          onChange={onSearch}
        />
      )}
      {groups.map(
        ({ title, items }) =>
          items.length > 0 && (
            <ListGroup key={title} title={title}>
              {items.map((consumer) => (
                <ListRow
                  key={consumer.name}
                  to={`/consumers/${consumer.name}`}
                  current={consumer.name === current}
                  name={consumer.name}
                  {...lookOf(consumer, outdated)}
                >
                  {briefOf(consumer)}
                  {expiryRemark(consumer.keys)}
                </ListRow>
              ))}
            </ListGroup>
          ),
      )}
      {consumers.length === 0 ? (
        <ListMessage role="status">
          <p>
            {outdated ? "No Consumers at the last read." : "No Consumers yet."}{" "}
            Create one here, or add a Key to an API: that creates a Consumer
            with its first Key and an Access.
          </p>
        </ListMessage>
      ) : (
        found.length === 0 && (
          <NoMatch
            what="Consumer"
            search={search}
            onClear={() => onSearch("")}
          />
        )
      )}
    </>
  );
}

/** How many work, in a sentence. An old answer does not say what works. */
function headline(consumers: Consumer[], outdated: boolean) {
  const total = consumers.length;
  if (total === 0) {
    return outdated ? "No Consumers at the last read." : "No Consumers yet.";
  }
  if (outdated) {
    return "What works now is not known.";
  }
  const working = consumers.filter(
    (consumer) => lookOf(consumer, false).gate === "ready",
  ).length;
  return working === total
    ? total === 1
      ? "Your Consumer is working."
      : `All ${total} Consumers are working.`
    : `${working} of ${total} ${total === 1 ? "Consumer is" : "Consumers are"} working.`;
}

function Why({ consumer }: { consumer: Consumer }) {
  const reasons = [...consumer.keys, ...consumer.apis].flatMap(
    ({ status, reason }) => (status !== "active" && reason ? [reason] : []),
  );
  return reasons.length > 0 ? (
    <ReasonDetails reason={reasons[0]!} />
  ) : (
    <p>
      {lookOf(consumer, false).gate === "error"
        ? "The cluster gave no cause."
        : "The Gateway is catching up. This updates by itself."}
    </p>
  );
}

/** Next to the list while no Consumer is open. */
export function ConsumersHome({
  consumers,
  outdated,
}: {
  consumers: Consumer[];
  outdated: boolean;
}) {
  const waiting = consumers.filter(needsYou);
  return (
    <ListHome title={headline(consumers, outdated)}>
      <p className="-mt-5 max-w-[60ch] text-lg text-pretty text-text-2">
        A Consumer is an application that calls your APIs. Open one to see its
        Keys and the APIs it has access to.
      </p>
      {waiting.length > 0 && (
        <Needs outdated={outdated}>
          {waiting.map((consumer) => {
            const { gate, word } = lookOf(consumer, outdated);
            return (
              <Need
                key={consumer.name}
                to={`/consumers/${consumer.name}`}
                gate={gate}
                name={consumer.name}
                word={word}
              >
                <Why consumer={consumer} />
              </Need>
            );
          })}
        </Needs>
      )}
    </ListHome>
  );
}
