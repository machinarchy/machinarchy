import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, expect, test, vi } from "vitest";
import { ApiError, request } from "../api";
import { Failure } from "../components/Failure";

afterEach(() => vi.unstubAllGlobals());

function mount(error: Error) {
  vi.stubGlobal("fetch", async () => new Response(JSON.stringify({ version: "1.2.3" })));
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/runs?host=db-primary"]}>
        <Failure title="Couldn't load runs" error={error} onRetry={() => {}} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

test("an API error keeps the request ID of the answer", async () => {
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 500, headers: { "X-Request-ID": "req-1" } }));
  await expect(request("/api/v1/me")).rejects.toMatchObject({ status: 500, requestId: "req-1" });
});

test("Copy gives time, page, status, request ID and version, and no query", async () => {
  const written = vi.fn(async () => {});
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: written } });
  const error = new ApiError(500, "it broke", undefined, "req-1");
  mount(error);
  expect(screen.getByText("req-1")).toBeTruthy();
  await vi.waitFor(async () => {
    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    await Promise.resolve();
    expect(written).toHaveBeenLastCalledWith(
      `Time: ${error.at.toISOString()}\nPage: /runs\nStatus: 500\nRequest ID: req-1\nServer version: 1.2.3`,
    );
  });
  expect(await screen.findByText("Copied")).toBeTruthy();
});

test("says so where the clipboard is not there", async () => {
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
  mount(new ApiError(502, "it broke", undefined, "req-2"));
  fireEvent.click(screen.getByRole("button", { name: "Copy" }));
  expect(await screen.findByText("Couldn't copy. Select the request ID instead.")).toBeTruthy();
});

test("shows no reference when there was no answer or no ID", () => {
  mount(new TypeError("Failed to fetch"));
  mount(new ApiError(502, "from a proxy"));
  expect(screen.queryByText("Copy")).toBeNull();
  expect(screen.queryByText(/Request/)).toBeNull();
});
