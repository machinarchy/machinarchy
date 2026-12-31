// People run what this window gives them with sudo, so the version in it is
// the server's own and nothing else gets in.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";
import { fileLink, installCommand, placeCommand, systemHere, tagOf } from "../cli";

let asked: string[];
let version: unknown;
let me: unknown;

beforeEach(() => {
  asked = [];
  version = { version: "0.60.0" };
  me = { id: 1, username: "maria", role: "owner" };
  vi.stubGlobal("fetch", async (path: string) => {
    asked.push(path);
    const replies: Record<string, unknown> = {
      "/api/v1/me": me,
      "/api/v1/version": version,
      "/api/v1/environments": [],
      "/api/v1/managed/hosts?limit=100": { items: [] },
      "/api/v1/managed/operations?limit=50": { items: [] },
    };
    const reply = replies[path];
    return new Response(JSON.stringify(reply ?? { error: "not found" }), { status: reply ? 200 : path === "/api/v1/me" ? 401 : 404 });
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
const open = async () => within(await screen.findByRole("dialog", { name: "Get the CLI" }));

test.each(["dev", "", "0.60", "0.60.0;reboot", "0.60.0 && x", "$(x)", "0.60.0\nreboot", "v0.60.0"])("version %j is no release", (given) => {
  expect(tagOf(given)).toBeUndefined();
});

test("a release has its tag, also a test release", () => {
  expect(tagOf("0.60.0")).toBe("v0.60.0");
  expect(tagOf("1.0.0-rc.1")).toBe("v1.0.0-rc.1");
});

test("every command checks the file against the release before it installs", () => {
  for (const system of ["darwin", "linux", "windows"] as const) {
    for (const command of [placeCommand("v0.60.0", system, "amd64"), installCommand("v0.60.0", system)]) {
      expect(command).toContain("https://github.com/machinarchy/machinarchy/releases/download/v0.60.0");
      const check = command.search(/shasum -a 256|sha256sum|Get-FileHash/);
      expect(check).toBeGreaterThan(0);
      expect(check).toBeLessThan(command.search(/sudo install|Move-Item/));
    }
  }
  expect(fileLink("v0.60.0", "windows", "arm64")).toBe("https://github.com/machinarchy/machinarchy/releases/download/v0.60.0/machinarchy-windows-arm64.exe");
});

test.each(["darwin", "linux"] as const)("on %s no other account can change the file before sudo installs it", (system) => {
  const command = installCommand("v0.60.0", system);
  expect(command.startsWith(`(d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT INT && cd "$d" &&\n`)).toBe(true);
  expect(command.endsWith("machinarchy version)")).toBe(true);
  // Each line hangs on the one before: a folder that cannot be made stops all.
  for (const line of command.split("\n").slice(0, -1)) expect(line).toMatch(/&&$/);
});

test("the browser's own system is picked", () => {
  expect(systemHere("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)")).toBe("darwin");
  expect(systemHere("Mozilla/5.0 (Windows NT 10.0; Win64; x64)")).toBe("windows");
  expect(systemHere("Mozilla/5.0 (X11; Linux x86_64)")).toBe("linux");
});

test("a click is offered first, a command is one switch away, and the page asks GitHub for nothing", async () => {
  mount("/hosts");
  await userEvent.click(await screen.findByRole("button", { name: "Your account" }));
  await userEvent.click(within(screen.getByRole("region", { name: "Your account" })).getByRole("button", { name: "Get the CLI" }));
  const dialog = await open();
  await userEvent.click(await dialog.findByRole("radio", { name: "macOS" }));
  expect(dialog.getByRole("link", { name: "Download for macOS" })).toHaveAttribute("href", fileLink("v0.60.0", "darwin", "arm64"));
  await userEvent.click(dialog.getByRole("button", { name: "Intel Mac?" }));
  expect(dialog.getByRole("link", { name: "Download for macOS" })).toHaveAttribute("href", fileLink("v0.60.0", "darwin", "amd64"));
  expect(dialog.getByLabelText("Command that checks the file and puts it in place").textContent).toBe(placeCommand("v0.60.0", "darwin", "amd64"));

  await userEvent.click(dialog.getByRole("radio", { name: "Windows" }));
  await userEvent.click(dialog.getByRole("radio", { name: "PowerShell" }));
  expect(dialog.getByLabelText("Command that installs the CLI").textContent).toBe(installCommand("v0.60.0", "windows"));
  expect(dialog.queryByRole("link", { name: /^Download for/ })).toBeNull();
  expect(asked.filter((path) => !path.startsWith("/"))).toEqual([]);

  await userEvent.click(dialog.getByRole("button", { name: "Done" }));
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("the address works before signing in, and closing leads back to the form", async () => {
  me = undefined;
  mount("/cli");
  const dialog = await open();
  expect(await dialog.findByRole("link", { name: /^Download for/ })).toBeInTheDocument();
  expect(dialog.getByLabelText("Command that signs in")).toHaveTextContent(`machinarchy login ${window.location.origin}`);
  await userEvent.click(dialog.getByRole("button", { name: "Close" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.getByRole("heading", { name: "Sign in" })).toBeInTheDocument();
});

test("the address works after signing in too", async () => {
  mount("/cli");
  const dialog = await open();
  await userEvent.click(dialog.getByRole("button", { name: "Done" }));
  expect(await screen.findByRole("heading", { name: "Welcome to Machinarchy" })).toBeInTheDocument();
  expect(screen.queryByRole("dialog")).toBeNull();
});

test.each([
  ["a development build", { version: "dev" }, /development build/],
  ["an unknown version", undefined, /Couldn't read which version/],
])("%s gets no command to install", async (_name, reply, says) => {
  version = reply;
  mount("/cli");
  const dialog = await open();
  expect(await dialog.findByText(says)).toBeInTheDocument();
  expect(dialog.queryByRole("link", { name: /^Download for/ })).toBeNull();
  expect(dialog.queryByLabelText("Command that installs the CLI")).toBeNull();
  expect(dialog.getByRole("link", { name: "Open releases" })).toHaveAttribute("href", "https://github.com/machinarchy/machinarchy/releases");
});

test("what is copied is said once, and only for the button that was pressed", async () => {
  const user = userEvent.setup();
  mount("/cli");
  const dialog = await open();
  await dialog.findByRole("link", { name: /^Download for/ });
  const buttons = dialog.getAllByRole("button", { name: "Copy" });
  await user.click(buttons[0]);
  expect(await dialog.findByText(/Now paste it into/)).toBeInTheDocument();
  expect(dialog.getAllByText(/Copied/)).toHaveLength(1);
  expect(await navigator.clipboard.readText()).toContain("checksums.txt");
});
