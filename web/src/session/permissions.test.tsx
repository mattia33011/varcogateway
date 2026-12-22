// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { meQuery } from "@/api/queries";
import { createQueryClient } from "@/api/query-client";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { ActionButton } from "@/session/action-button";
import { server } from "@/test/server";
import { expectUnavailable } from "@/test/unavailable";

async function show(scenario: MockScenario, disabled = false) {
  server.use(...createHandlers(createState(scenario)));
  const client = createQueryClient();
  await client.fetchQuery(meQuery);
  const onClick = vi.fn();
  render(
    <QueryClientProvider client={client}>
      <ActionButton action="apis.create" onClick={onClick} disabled={disabled}>
        Create API
      </ActionButton>
    </QueryClientProvider>,
  );
  return {
    button: screen.getByRole("button", { name: "Create API" }),
    onClick,
  };
}

describe("action button", () => {
  it("works for who is allowed", async () => {
    const { button, onClick } = await show("editor");
    await userEvent.click(button);
    expect(onClick).toHaveBeenCalledOnce();
    expect(button).not.toHaveAttribute("title");
  });

  it("is disabled, and says why, for who is not", async () => {
    const { button, onClick } = await show("read-only");
    expectUnavailable(button);
    // The keyboard reaches it, and Enter and Space do nothing.
    await userEvent.tab();
    expect(button).toHaveFocus();
    await userEvent.keyboard("{Enter} ");
    await userEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
  });

  it("follows the single action, not a role", async () => {
    const state = createState("editor");
    state.me.actions = ["consumers.create"];
    server.use(...createHandlers(state));
    const client = createQueryClient();
    await client.fetchQuery(meQuery);
    render(
      <QueryClientProvider client={client}>
        <ActionButton action="apis.create">Create API</ActionButton>
        <ActionButton action="consumers.create">New consumer</ActionButton>
      </QueryClientProvider>,
    );
    expectUnavailable(screen.getByRole("button", { name: "Create API" }));
    expect(screen.getByRole("button", { name: "New consumer" })).toBeEnabled();
  });

  it("stays plainly disabled for another reason without a reason", async () => {
    const { button } = await show("editor", true);
    expect(button).toBeDisabled();
    expect(button).not.toHaveAttribute("aria-disabled");
  });

  it("is disabled until the permissions are known", async () => {
    server.use(...createHandlers(createState("editor")));
    render(
      <QueryClientProvider client={createQueryClient()}>
        <ActionButton action="apis.create">Create API</ActionButton>
      </QueryClientProvider>,
    );
    const button = screen.getByRole("button", { name: "Create API" });
    expectUnavailable(button);
    await waitFor(() =>
      expect(
        screen.getByRole("button", { name: "Create API" }),
      ).not.toHaveAttribute("aria-disabled"),
    );
  });
});
