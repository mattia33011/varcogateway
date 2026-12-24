// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { apiQuery } from "@/api/queries";
import { Differences } from "@/apis/differences";
import { shownSpec } from "@/apis/list";
import { toForm } from "@/apis/spec-form";
import { Box } from "@/components/box";
import { PromoteApi } from "@/environments/promote-api";
import { promotedChanges, settings } from "@/environments/promoted";

type Api = Schemas["Api"];

const link = "text-primary underline underline-offset-4";

const ApiLink = ({ name }: { name: string }) => (
  <Link to={`/apis/${name}`} className={`${link} font-medium wrap-anywhere`}>
    {name}
  </Link>
);

function Row({
  children,
  action,
  below,
}: {
  children: ReactNode;
  action?: ReactNode;
  below?: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-3 border-t py-4">
      <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
        <div className="flex max-w-[70ch] min-w-0 flex-[1_1_320px] flex-col gap-1 text-pretty">
          {children}
        </div>
        {action}
      </div>
      {below}
    </div>
  );
}

/** The two APIs side by side, only where a promotion would make them equal. */
function Compared({
  first,
  second,
}: {
  first: { api: Api | undefined; title: string };
  second: { api: Api | undefined; title: string };
}) {
  if (!first.api || !second.api) {
    return null;
  }
  const from = toForm(shownSpec(first.api));
  const to = toForm(shownSpec(second.api));
  const changed = promotedChanges(from, to);
  return changed.length > 0 ? (
    <Differences
      label={`Differences between ${first.title} and ${second.title}`}
      fields={changed}
      columns={[
        { title: first.title, values: from },
        { title: second.title, values: to },
      ]}
    />
  ) : null;
}

/** The API of the environment before, which this one follows. */
function Before({ api, from }: { api: Api; from: Schemas["PromotedFrom"] }) {
  const count = from.differences.length;
  const differs = from.exists && count > 0;
  const { data } = useQuery({ ...apiQuery(from.apiName), enabled: differs });
  if (!from.exists) {
    return (
      <Row>
        <p>
          It was promoted from <strong>{from.apiName}</strong>, which is not
          there any more.
        </p>
      </Row>
    );
  }
  return (
    <Row
      below={
        differs && (
          <Compared
            first={{ api: data, title: from.environment ?? from.apiName }}
            second={{ api, title: api.environment ?? api.name }}
          />
        )
      }
    >
      <p>
        Follows <ApiLink name={from.apiName} />
        {from.environment && <> of {from.environment}</>}.{" "}
        {!from.deployed
          ? "That one is not deployed now, so there is nothing to compare."
          : count === 0
            ? "The settings that are promoted are the same."
            : `${settings(count)} ${count === 1 ? "differs" : "differ"}. To take what runs there, promote it again from its page.`}
      </p>
    </Row>
  );
}

function Follower({
  api,
  target,
  environment,
}: {
  api: Api;
  target: Schemas["PromotionTarget"];
  environment: string;
}) {
  const count = target.differences.length;
  const { data } = useQuery({
    ...apiQuery(target.apiName),
    enabled: api.deployed && count > 0,
  });
  if (!api.deployed) {
    return (
      <p>
        <ApiLink name={target.apiName} /> follows this API in {environment}.
      </p>
    );
  }
  if (count === 0) {
    return (
      <p>
        <ApiLink name={target.apiName} /> has the same settings
        {target.deployed ? "." : " in its draft, still to be deployed."}
      </p>
    );
  }
  return (
    <div className="flex flex-col gap-3">
      <p>
        <ApiLink name={target.apiName} /> is behind by {settings(count)}.
        {target.draftDifferences.length === 0 &&
          " Its draft has them already: deploy it there."}
      </p>
      <Compared
        first={{ api, title: api.environment ?? api.name }}
        second={{ api: data, title: environment }}
      />
    </div>
  );
}

function After({
  api,
  promotion,
  gateways,
}: {
  api: Api;
  promotion: Schemas["Promotion"];
  gateways: Schemas["Gateway"][] | undefined;
}) {
  const { environment, blocked } = promotion;
  const linked = promotion.targets.filter((target) => target.linked);
  // With nothing left to write there is nothing to promote.
  const upToDate =
    linked.length > 0 &&
    linked.every((target) => target.draftDifferences.length === 0);
  return (
    <Row
      action={
        (!upToDate || blocked) && (
          <PromoteApi api={api} promotion={promotion} gateways={gateways} />
        )
      }
      below={linked.map((target) => (
        <Follower
          key={target.apiName}
          api={api}
          target={target}
          environment={environment}
        />
      ))}
    >
      <h3 className="font-sans text-base font-semibold tracking-normal">
        Next: {environment}
      </h3>
      {linked.length === 0 && (
        <p className="text-sm text-text-2">
          No API there follows this one yet.
        </p>
      )}
      {blocked && <p className="text-sm text-text-2">{blocked}</p>}
    </Row>
  );
}

/** Where an API stands in the order of the environments. */
export function EnvironmentsBox({
  api,
  gateways,
}: {
  api: Api;
  gateways: Schemas["Gateway"][] | undefined;
}) {
  const { environment, promotedFrom, promotion } = api;
  if (!promotedFrom && !promotion) {
    return null;
  }
  return (
    <Box
      title="Environments"
      description={environment && `This API is in ${environment}.`}
    >
      {promotedFrom && <Before api={api} from={promotedFrom} />}
      {promotion && (
        <After api={api} promotion={promotion} gateways={gateways} />
      )}
    </Box>
  );
}
