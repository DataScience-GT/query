// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { useEmailLimitDialog } from "../EmailLimitDialog";

afterEach(cleanup);

function Page() {
  const emailLimit = useEmailLimitDialog();
  return (
    <>
      <button type="button" onClick={emailLimit.show}>
        send
      </button>
      {emailLimit.dialog}
    </>
  );
}

describe("EmailLimitDialog", () => {
  it("opens when a send comes back limited, and closes from its button", () => {
    render(<Page />);
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "send" }));

    expect(screen.getByRole("dialog", { name: "Email limit reached" })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Let's roll" }));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("closes on Escape too, and can be shown again", () => {
    render(<Page />);
    fireEvent.click(screen.getByRole("button", { name: "send" }));
    act(() => {
      fireEvent.keyDown(document, { key: "Escape" });
    });
    expect(screen.queryByRole("dialog")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "send" }));
    expect(screen.getByRole("dialog")).toBeTruthy();
  });
});
