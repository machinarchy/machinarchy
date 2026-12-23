import { act, render } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { Took } from "../components/Took";
import { duration } from "../status";

afterEach(() => vi.useRealTimers());

test("says how long in one or two units", () => {
  expect([400, 12_000, 245_000, 7_800_000].map(duration)).toEqual(["<1 s", "12 s", "4 min 5 s", "2 h 10 min"]);
});

test("counts from the start of the work to its end", () => {
  const view = render(<Took startedAt="2026-01-01T10:00:00Z" finishedAt="2026-01-01T10:00:12Z" state="Succeeded" label="took " />);
  expect(view.container).toHaveTextContent("took 12 s");
});

test("keeps counting while the run goes on", () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-01-01T10:00:40Z"));
  const view = render(<Took startedAt="2026-01-01T10:00:00Z" state="Running" />);
  expect(view.container).toHaveTextContent("running for 40 s");
  act(() => vi.advanceTimersByTime(2_000));
  expect(view.container).toHaveTextContent("running for 42 s");
});

test("shows nothing for a run that never started or has no end to count to", () => {
  expect(render(<Took state="Cancelled" finishedAt="2026-01-01T10:00:12Z" />).container).toBeEmptyDOMElement();
  expect(render(<Took state="Interrupted" startedAt="2026-01-01T10:00:00Z" />).container).toBeEmptyDOMElement();
});
