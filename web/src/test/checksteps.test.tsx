import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, expect, test, vi } from "vitest";
import type { CheckStep, HostCheck } from "../api";
import { App } from "../App";
import { CheckSteps } from "../components/CheckSteps";

afterEach(() => vi.unstubAllGlobals());

const step = (name: string, state: CheckStep["state"], more: Partial<CheckStep> = {}): CheckStep => ({ name, state, ...more });
const refused = { summary: "The host refused the connection.", why: "Nothing accepts SSH there.", next: "Check the port." };
const closedPort = {
  hostId: "1",
  ready: false,
  reachable: false,
  reason: "ConnectionRefused",
  explanation: refused,
  steps: [
    step("address", "ok"),
    step("port", "failed", { reason: "ConnectionRefused", explanation: refused }),
    step("hostKey", "notChecked"),
    step("login", "notChecked"),
    step("executor", "notChecked"),
  ],
} satisfies HostCheck;
const signedIn = (executor: CheckStep): HostCheck => ({
  hostId: "1",
  ready: true,
  reachable: true,
  reason: "SSHVerified",
  steps: [step("address", "ok"), step("port", "ok"), step("hostKey", "ok"), step("login", "ok"), executor],
});

const lines = () => within(screen.getByRole("list", { name: "Steps of the check" })).getAllByRole("listitem").map((li) => li.textContent);

test("a check stops at the first step that failed", () => {
  render(<CheckSteps check={closedPort} />);
  expect(lines()).toEqual(["AddressOK", "PortFailed", "Host keyNot checked", "Sign-inNot checked", "ExecutorNot checked"]);
});

test("a first key waits for a person and is no fault", () => {
  render(<CheckSteps check={{ ...closedPort, reason: "HostKeyPendingApproval", steps: [step("hostKey", "failed", { reason: "HostKeyPendingApproval" })] }} />);
  expect(lines()).toEqual(["Host keyWaits for you"]);
});

test("the executor shows what the last run found, with the next step", () => {
  const { rerender } = render(<CheckSteps check={signedIn(step("executor", "notChecked"))} />);
  expect(lines()[4]).toBe("ExecutorNot checkednothing has run on this host yet");
  const missing = { summary: "Commands cannot run on this host yet.", why: "It lacks gzip.", next: "Install it on the host." };
  rerender(<CheckSteps check={signedIn(step("executor", "failed", { reason: "ExecutorToolMissing", lastKnownAt: "2020-01-01T00:00:00Z", explanation: missing }))} />);
  expect(lines()[4]).toMatch(/^ExecutorFailedlast known /);
  expect(screen.getByText(/Install it on the host/)).toBeInTheDocument();
});

test("an agent host and an older server have no steps", () => {
  const { container } = render(<CheckSteps check={{ ...closedPort, steps: undefined }} />);
  expect(container).toBeEmptyDOMElement();
});

function openHost(answer: unknown, status = 200, conditions: unknown[] = []) {
  const host = {
    metadata: { id: "1", name: "web-01", createdAt: "", updatedAt: "" },
    spec: { accessTarget: { endpoint: "10.0.1.1:22" } },
    status: { phase: "Active", conditions },
  };
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (body: unknown, code = 200) => new Response(JSON.stringify(body), { status: code });
    if (init?.method === "POST") return json(answer, status);
    const replies: Record<string, unknown> = {
      "/api/v1/me": { id: 1, username: "maria", role: "owner" },
      "/api/v1/environments": [],
      "/api/v1/managed/operations?limit=50": { items: [] },
      "/api/v1/managed/hosts?limit=100": { items: [host] },
      "/api/v1/managed/hosts/1": host,
    };
    return path in replies ? json(replies[path]) : json({}, 404);
  });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/hosts/1"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

test("Check now shows the steps and the next step on the host's page", async () => {
  openHost(closedPort);
  await userEvent.click(await screen.findByRole("button", { name: "Check now" }));
  const answer = within(await screen.findByRole("region", { name: "This check" }));
  expect(await answer.findByText("Failed")).toBeInTheDocument();
  expect(answer.getByText(/Check the port/)).toBeInTheDocument();
});

test("the page does not explain the same problem twice", async () => {
  openHost(closedPort, 200, [{ type: "Ready", status: "False", reason: "ConnectionRefused", explanation: refused }]);
  await userEvent.click(await screen.findByRole("button", { name: "Check again" }));
  const answer = within(await screen.findByRole("region", { name: "This check" }));
  expect(await answer.findByText("Failed")).toBeInTheDocument();
  expect(answer.queryByText(/Check the port/)).toBeNull();
});

test("a check that gets no answer says so", async () => {
  openHost({ error: "a check of this host is already running" }, 409);
  await userEvent.click(await screen.findByRole("button", { name: "Check now" }));
  expect(await screen.findByText(/already running/)).toBeInTheDocument();
});
