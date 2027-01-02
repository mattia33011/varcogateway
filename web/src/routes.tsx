// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Navigate, type RouteObject } from "react-router";

import { AppLayout } from "@/components/app-layout";
import { CatalogPage } from "@/pages/catalog";
import { ApplicationsPage } from "@/pages/applications";
import { ApiPage } from "@/pages/api";
import { ApisPage } from "@/pages/apis";
import { ConsumerPage } from "@/pages/consumer";
import { ConsumersPage } from "@/pages/consumers";
import { HistoryPage } from "@/pages/history";
import { NotFoundPage } from "@/pages/not-found";
import { ReleasesPage } from "@/pages/releases";
import { RequestsPage } from "@/pages/requests";
import { signedOutPath } from "@/session/login";
import { SignedOutScreen } from "@/session/screens";
import { ForAction } from "@/session/for-action";
import { ForLevel } from "@/session/for-level";
import { SessionGate } from "@/session/session-gate";

export const routes: RouteObject[] = [
  { path: signedOutPath, element: <SignedOutScreen /> },
  {
    path: "/",
    element: (
      <SessionGate>
        <AppLayout />
      </SessionGate>
    ),
    children: [
      { index: true, element: <Navigate to="/apis" replace /> },
      // The same address, the screen of each level: a Developer has the
      // catalog, an Operator the list of APIs.
      {
        path: "apis",
        element: (
          <ForLevel developer={<CatalogPage />} operator={<ApisPage />} />
        ),
        children: [{ path: ":apiName", element: <ApiPage /> }],
      },
      {
        path: "applications",
        element: <ForLevel developer={<ApplicationsPage />} />,
        // The page itself shows the application of the address.
        children: [{ path: ":applicationName", element: null }],
      },
      {
        path: "consumers",
        element: <ForLevel operator={<ConsumersPage />} />,
        children: [{ path: ":consumerName", element: <ConsumerPage /> }],
      },
      {
        path: "requests",
        element: (
          <ForAction action="requests.decide">
            <RequestsPage />
          </ForAction>
        ),
        // The page itself shows the request of the address.
        children: [{ path: ":requestId", element: null }],
      },
      { path: "history", element: <ForLevel operator={<HistoryPage />} /> },
      { path: "releases", element: <ForLevel operator={<ReleasesPage />} /> },
      { path: "*", element: <NotFoundPage /> },
    ],
  },
];
