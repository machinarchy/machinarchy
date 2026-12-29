import { expect, test } from "vitest";
import { visible } from "../visible";

test("visible spells out what nobody sees, also characters that count as printable", () => {
  expect(visible("config.apply file /etc/größe 文\n\t")).toBe("config.apply file /etc/größe 文\n\t");
  expect(visible("a\u200bb\u202ec\u2028")).toBe("a\\u{200b}b\\u{202e}c\\u{2028}");
  for (const c of ["\u3164", "\u115f", "\uffa0", "\u034f", "\u17b4", "\u180b", "\u2800", "\ufe0f", "\u{e0100}"]) {
    expect(visible(`a${c}b`)).toBe(`a\\u{${c.codePointAt(0)!.toString(16)}}b`);
  }
});
