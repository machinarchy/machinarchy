import { render } from "@testing-library/react";
import { expect, test } from "vitest";
import { Ago } from "../components/Ago";

const at = "2026-01-02T03:04:05Z";
const exact = new Date(at).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "long" });

test("shows the exact time on hover, on focus and to a screen reader", () => {
  const time = render(<Ago at={at} />).container.querySelector("time")!;
  expect(time).toHaveAttribute("datetime", at);
  expect(time).toHaveAttribute("title", exact);
  expect(time).toHaveAttribute("data-exact", exact);
  expect(time).toHaveAttribute("tabindex", "0");
  expect(time).toHaveTextContent(/ago, /);
  expect(time.querySelector(".sr")?.textContent).toBe(`, ${exact}`);
});

test("inside a link it adds no tab stop, and no time reads never", () => {
  expect(render(<Ago at={at} focusable={false} />).container.querySelector("time")).not.toHaveAttribute("tabindex");
  expect(render(<Ago at={undefined} />).container).toHaveTextContent("never");
});
