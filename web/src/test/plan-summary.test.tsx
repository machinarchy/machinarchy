// The CLI reads the same cases (internal/cli/commands/shared/plansummary_test.go), so both say the same about a plan.
import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
import { planSummary } from "../components/PlanSummary";

const { cases } = JSON.parse(readFileSync("../internal/cli/commands/shared/testdata/plan-summaries.json", "utf8")) as {
  cases: { name: string; hosts: { state: string; items: string[] | null }[]; line: string }[];
};

test.each(cases)("$name", ({ hosts, line }) => {
  expect(planSummary(hosts.map((h) => ({ state: h.state, items: h.items && h.items.map((status) => ({ status })) })))).toBe(line);
});
