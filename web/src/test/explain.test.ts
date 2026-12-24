import { expect, test } from "vitest";
import { explain } from "../status";

const explanation = { summary: "The host refused the connection.", why: "Nothing listens there.", next: "Check the port." };

test("a refusal by the network rules shows the server's words", () => {
  const message = "this server does not allow SSH to this port; an owner can add the port to the setting ssh.allowedPorts";
  expect(explain({ reason: "TargetNotAllowed", message, explanation })).toBe(message);
  expect(explain({ reason: "TargetNotAllowed", explanation })).toContain("refused the connection");
});

test("a reason is told in the server's words, and by its name only when there are none", () => {
  expect(explain({ reason: "ConnectionRefused", message: "other", explanation })).toBe("The host refused the connection. Check the port.");
  expect(explain({ reason: "Newer", message: "other" })).toBe("other");
  expect(explain({ reason: "Newer" })).toBe("Newer");
});

test("without the server's words, a key that waits does not show its fingerprint", () => {
  expect(explain({ reason: "HostKeyPendingApproval", message: "an owner must approve SHA256:abc" })).not.toContain("SHA256");
});
