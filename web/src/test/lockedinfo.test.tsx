// The (i) beside a host that cannot run: what its status means, why it is
// locked and what to do, in the words of the Host page.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const HOSTS = "/api/v1/managed/hosts";
const explanation = {
  summary: "The host answered for the first time and waits for you.",
  why: "Its SSH key has to be compared once, before anything signs in.",
  next: "Compare the key with the one on the machine, then trust it.",
  command: "machinarchy hosts trust web-14",
};
const host = (id: string, name: string, ready: object, spec: object = { accessTarget: { endpoint: `10.0.0.${id}:22` } }) => ({
  metadata: { id, name, labels: {}, createdAt: "", updatedAt: "" },
  spec,
  status: { phase: "Active", conditions: [{ type: "Ready", ...ready }] },
});
const ok = { status: "True", reason: "SSHVerified" };
const locked = host("4", "web-14", { status: "False", reason: "HostKeyPendingApproval", message: "SHA256:whole-fingerprint", explanation });
const refusal = {
  summary: "The host refused the connection.",
  why: "Nothing listens on that port, or a firewall answers for it.",
  next: "Check that SSH is running there and the port is right, then test it.",
  command: "machinarchy hosts check web-09",
};
const refused = host("5", "web-09", { status: "False", reason: "ConnectionRefused", message: "connection refused", explanation: refusal });

beforeEach(() => {
  const hosts = [host("1", "web-01", ok), locked, refused, host("6", "edge-01", { status: "True", reason: "AgentConnected" }, {})];
  const replies: Record<string, unknown> = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [],
    [`${HOSTS}?limit=100`]: { items: hosts },
    [`${HOSTS}/5`]: refused,
  };
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string) => {
    if (path === "/api/v1/managed/operations/preview")
      return new Response(JSON.stringify({ hosts: [], leftOut: [{ hostId: "6", name: "edge-01", reason: "Its agent runs capabilities, not programs." }], targetsHash: "h" }));
    return new Response(JSON.stringify(replies[path] ?? {}), { status: path in replies ? 200 : 404 });
  });
});
afterEach(() => vi.unstubAllGlobals());

const mount = (path: string) =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
async function info(name = "web-14") {
  mount("/hosts");
  await screen.findByRole("link", { name: "web-01" });
  await userEvent.click(screen.getByRole("button", { name: "Run" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run on hosts" }));
  await userEvent.click(drawer.getByRole("button", { name: "Change the hosts" }));
  return drawer.findByRole("button", { name: `Why ${name} cannot run` });
}

test("a screen reader hears the status, why and the next step, and the way to the host is there", async () => {
  const button = await info();
  expect(button).toHaveAccessibleDescription(/^Waiting for key check/);
  for (const text of [explanation.summary, explanation.why, `Next: ${explanation.next}`, explanation.command, "Locked, because no run can start there until this is solved."])
    expect(button).toHaveAccessibleDescription(expect.stringContaining(text));
  expect(within(button.closest("li")!).getByRole("link", { name: "Open web-14" })).toHaveAttribute("href", "/hosts/4");
  // The fingerprint has to be read on the machine.
  expect(document.body.textContent).not.toContain("whole-fingerprint");
});

test("it is the text of the Host page", async () => {
  const button = await info("web-09");
  const said = document.getElementById(button.getAttribute("aria-describedby")!)!.querySelector(".explained")!.textContent;
  cleanup();
  mount("/hosts/5");
  await screen.findByText(new RegExp(refusal.summary));
  expect(document.querySelector(".explained")!.textContent).toBe(said);
});

test("the pointer and the focus open it, Escape closes only the message", async () => {
  const button = await info();
  expect(screen.queryByRole("tooltip")).toBeNull();
  await userEvent.hover(button);
  expect(screen.getByRole("tooltip")).toHaveTextContent(explanation.next);
  await userEvent.unhover(button);
  expect(screen.queryByRole("tooltip")).toBeNull();
  within(button.closest("li")!).getByRole("link", { name: "Open web-14" }).focus();
  await userEvent.tab();
  expect(button).toHaveFocus();
  expect(screen.getByRole("tooltip")).toBeVisible();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("tooltip")).toBeNull();
  expect(screen.getByRole("dialog", { name: "Run on hosts" })).toBeInTheDocument();
});

test.each(["{Enter}", " ", "tap"])("%s opens it and picks no host", async (how) => {
  const button = await info();
  const press = () => (how === "tap" ? userEvent.pointer({ keys: "[TouchA]", target: button }) : userEvent.keyboard(how));
  if (how !== "tap") {
    button.focus();
    await userEvent.keyboard("{Escape}");
  }
  await press();
  expect(screen.getByRole("tooltip")).toBeVisible();
  await press();
  expect(screen.queryByRole("tooltip")).toBeNull();
  expect(screen.getByRole("button", { name: "Run on 0 hosts" })).toBeDisabled();
});

test("a host whose agent runs no programs says so in the server's words", async () => {
  const button = await info("edge-01");
  expect(button).toHaveAccessibleDescription(/^Runs no programs.*Its agent runs capabilities, not programs\./);
});

test("a tap on another (i) moves nothing until it is done", async () => {
  const user = userEvent.setup();
  const first = await info();
  const other = screen.getByRole("button", { name: "Why web-09 cannot run" });
  await user.click(first);
  // Were the first message to close now, the rows would move under the finger.
  await user.pointer({ keys: "[MouseLeft>]", target: other });
  expect(document.getElementById(first.getAttribute("aria-describedby")!)).toBeVisible();
  await user.pointer({ keys: "[/MouseLeft]", target: other });
  expect(other).toHaveFocus();
  expect(screen.getAllByRole("tooltip")).toHaveLength(1);
  expect(screen.getByRole("tooltip")).toHaveTextContent(refusal.summary);
});
