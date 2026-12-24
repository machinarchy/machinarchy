// The output of one host: copy it, and find text in it.
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import type { Operation } from "../api";
import { RunTargets } from "../run/RunTargets";

const operation = {
  id: "op-1",
  status: { state: "Succeeded", targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Succeeded" }] },
} as unknown as Operation;

function mount(stdout: string, stderr = "", truncated = false) {
  return render(<RunTargets operation={operation} output={{ "1": { stdout, stderr, truncated } }} />);
}

function clipboard(value: unknown) {
  Object.defineProperty(navigator, "clipboard", { configurable: true, value });
}

afterEach(() => vi.restoreAllMocks());

test("Copy takes what is shown of this host, errors too", async () => {
  const user = userEvent.setup();
  const writeText = vi.fn(async () => {});
  clipboard({ writeText });
  mount("up 3 days\n", "warning: x\n");
  await user.click(screen.getByRole("button", { name: "Copy the output of web-01" }));
  expect(writeText).toHaveBeenCalledWith("up 3 days\nwarning: x\n");
  expect(screen.getByText("Copied")).toBeInTheDocument();
});

test("Copy says when part of the output was not kept", async () => {
  const user = userEvent.setup();
  clipboard({ writeText: async () => {} });
  mount("tail", "", true);
  await user.click(screen.getByRole("button", { name: "Copy the output of web-01" }));
  expect(screen.getByText("Copied what is shown. Part of the output was not kept.")).toBeInTheDocument();
});

test("without HTTPS Copy says why it cannot", async () => {
  const user = userEvent.setup();
  clipboard(undefined);
  mount("up");
  await user.click(screen.getByRole("button", { name: "Copy the output of web-01" }));
  expect(await screen.findByText(/only over HTTPS\. Select the output instead\./)).toBeInTheDocument();
});

test("a browser that refuses the clipboard is not blamed on HTTPS", async () => {
  const user = userEvent.setup();
  clipboard({
    writeText: async () => {
      throw new Error("denied");
    },
  });
  mount("up");
  await user.click(screen.getByRole("button", { name: "Copy the output of web-01" }));
  expect(await screen.findByText("Couldn't copy. Select the output instead.")).toBeInTheDocument();
});

test("Find marks every match, counts them and keeps the text", async () => {
  const user = userEvent.setup();
  mount("Error one\nfine\n", "error two <b>\n");
  await user.click(screen.getByRole("button", { name: "Find in the output of web-01" }));
  await user.type(screen.getByRole("searchbox", { name: "Find in the output of web-01" }), "error");
  expect([...document.querySelectorAll("mark")].map((m) => m.textContent)).toEqual(["Error", "error"]);
  expect(screen.getByText("1 of 2")).toBeInTheDocument();
  expect(screen.getByLabelText("Output from web-01").textContent).toBe("Error one\nfine\n");
  expect(screen.getByLabelText("Errors from web-01").textContent).toBe("error two <b>\n");
  await user.keyboard("{Enter}");
  expect(screen.getByText("2 of 2")).toBeInTheDocument();
  await user.keyboard("{Enter}");
  expect(screen.getByText("1 of 2")).toBeInTheDocument();
});

test("Find says when there is no match, and Escape closes it", async () => {
  const user = userEvent.setup();
  mount("up");
  await user.click(screen.getByRole("button", { name: "Find in the output of web-01" }));
  await user.type(screen.getByRole("searchbox"), "zz");
  expect(screen.getByText("Not found")).toBeInTheDocument();
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("searchbox")).toBeNull();
  expect(document.querySelector("mark")).toBeNull();
});

test("a host with no output has neither", () => {
  mount("");
  expect(screen.queryByRole("button")).toBeNull();
});

test("a failed host says what happened, whether it ran and what to do", () => {
  const failed = {
    id: "op-1",
    status: {
      state: "Failed",
      targets: [
        {
          spec: { hostId: "1", displayName: "web-01" },
          state: "Failed",
          result: {
            errorClass: "timeout",
            explanation: { summary: "It took too long.", ran: "unknown", why: "It was stopped.", next: "Look at the host.", command: "machinarchy run r-1 --host web-01" },
          },
        },
      ],
    },
  } as unknown as Operation;
  render(<RunTargets operation={failed} output={{}} />);
  const target = screen.getByRole("region", { name: "web-01" });
  for (const text of ["timeout", "It took too long.", "It was stopped.", "unknown, it may have run", "Look at the host.", "machinarchy run r-1 --host web-01"])
    expect(target).toHaveTextContent(text);
});
