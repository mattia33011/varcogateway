// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { ReasonButton } from "@/components/reason-button";

describe("reason button", () => {
  it("is reached with Tab, and its reason is its description", async () => {
    render(
      <>
        <button>Before</button>
        <ReasonButton reason="Not now.">Save</ReasonButton>
      </>,
    );
    await userEvent.tab();
    await userEvent.tab();
    const button = screen.getByRole("button", { name: "Save" });
    expect(button).toHaveFocus();
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).not.toBeDisabled();
    expect(button).toHaveAccessibleDescription("Not now.");
  });

  it("shows the reason in a tooltip on focus", async () => {
    render(<ReasonButton reason="Not now.">Save</ReasonButton>);
    await userEvent.tab();
    expect(await screen.findByRole("tooltip")).toHaveTextContent("Not now.");
    expect(screen.getByRole("button")).toHaveAccessibleDescription("Not now.");
  });

  it("does nothing on a click, Enter or Space", async () => {
    const onClick = vi.fn();
    render(
      <ReasonButton reason="Not now." onClick={onClick}>
        Save
      </ReasonButton>,
    );
    const button = screen.getByRole("button", { name: "Save" });
    await userEvent.click(button);
    await userEvent.tab();
    await userEvent.keyboard("{Enter} ");
    expect(onClick).not.toHaveBeenCalled();
  });

  it("does not submit a form, by click or by Enter in a field", async () => {
    const onSubmit = vi.fn((event: { preventDefault: () => void }) =>
      event.preventDefault(),
    );
    render(
      <form onSubmit={onSubmit}>
        <input aria-label="Name" />
        <ReasonButton type="submit" reason="Not now.">
          Save
        </ReasonButton>
      </form>,
    );
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await userEvent.type(screen.getByRole("textbox"), "x{Enter}");
    await userEvent.tab();
    await userEvent.keyboard("{Enter} ");
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("is a plain button without a reason", async () => {
    const onClick = vi.fn();
    const { rerender } = render(
      <ReasonButton onClick={onClick}>Save</ReasonButton>,
    );
    await userEvent.click(screen.getByRole("button"));
    expect(onClick).toHaveBeenCalledOnce();
    expect(screen.getByRole("button")).not.toHaveAttribute("aria-disabled");
    rerender(
      <ReasonButton disabled onClick={onClick}>
        Save
      </ReasonButton>,
    );
    expect(screen.getByRole("button")).toBeDisabled();
  });
});
