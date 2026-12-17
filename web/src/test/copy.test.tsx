import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { CopyCommand } from "../components/CopyCommand";

test("Copy puts the command on the clipboard and says so", async () => {
  const user = userEvent.setup();
  render(<CopyCommand command="machinarchy hosts add web-01 10.0.1.1" />);
  await user.click(screen.getByRole("button", { name: "Copy" }));
  expect(await navigator.clipboard.readText()).toBe("machinarchy hosts add web-01 10.0.1.1");
  expect(screen.getByText("Copied")).toBeInTheDocument();
});

test("a clipboard that refuses says to select the command", async () => {
  const user = userEvent.setup();
  render(<CopyCommand command="machinarchy hosts list" />);
  vi.spyOn(navigator.clipboard, "writeText").mockRejectedValueOnce(new Error("denied"));
  await user.click(screen.getByRole("button", { name: "Copy" }));
  expect(await screen.findByText(/Couldn't copy/)).toBeInTheDocument();
});
