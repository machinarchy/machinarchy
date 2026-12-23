import { expect, test } from "vitest";
import { explain } from "../status";

test("a refusal by the network rules shows the server's words", () => {
  const said = "this server does not allow SSH to this port; an owner can add the port to the setting ssh.allowedPorts";
  expect(explain("TargetNotAllowed", said)).toBe(said);
  expect(explain("TargetNotAllowed")).toContain("rules do not allow");
  expect(explain("ConnectionRefused", "other")).toContain("refused");
});
