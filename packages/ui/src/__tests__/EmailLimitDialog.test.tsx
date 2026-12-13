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
  it("stays out of the way until a send comes back limited", () => {
    render(<Page />);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("says when to come back, and closes on 'Let's roll'", () => {
    render(<Page />);
    fireEvent.click(screen.getByRole("button", { name: "send" }));

    const dialog = screen.getByRole("dialog", { name: "Email limit reached" });
    expect(dialog.textContent).toContain("Hey!");
    expect(dialog.textContent).toContain(
      "We've hit our email limit for now. Come back in an hour, please.",
    );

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
