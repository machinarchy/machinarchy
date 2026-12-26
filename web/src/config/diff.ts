// Which lines differ between two revisions. It compares what the server
// returned for each, so nothing is shown that a revision itself does not show.
export interface DiffLine {
  op: "+" | "-" | " ";
  text: string;
}

const isBranch = (value: unknown): value is object => typeof value === "object" && value !== null && Object.keys(value).length > 0;

/** A document as lines, like YAML: each line of a longer text is a line of its own. */
export function documentLines(value: unknown): string[] {
  if (isBranch(value)) {
    const list = Array.isArray(value);
    return Object.entries(value).flatMap(([key, member]) => {
      const lines = documentLines(member);
      if (list) return lines.map((line, i) => (i === 0 ? `- ${line}` : `  ${line}`));
      if (isBranch(member)) return [`${key}:`, ...lines.map((line) => `  ${line}`)];
      return lines.map((line, i) => (i === 0 ? `${key}: ${line}` : `  ${line}`));
    });
  }
  if (typeof value === "string" && value.includes("\n")) {
    const text = value.split("\n");
    // As in YAML, "|-" says that the text has no line break at its end.
    if (text[text.length - 1] === "") return ["|", ...text.slice(0, -1)];
    return ["|-", ...text];
  }
  return [JSON.stringify(value) ?? "null"];
}

// The table grows with both sides; past this the part that differs is shown as
// removed and added as a whole.
const MAX_CELLS = 4_000_000;

export function diffLines(before: string[], after: string[]): DiffLine[] {
  let head = 0;
  while (head < before.length && head < after.length && before[head] === after[head]) head++;
  let tail = 0;
  while (tail < before.length - head && tail < after.length - head && before[before.length - 1 - tail] === after[after.length - 1 - tail]) tail++;
  const a = before.slice(head, before.length - tail);
  const b = after.slice(head, after.length - tail);
  const same = (text: string): DiffLine => ({ op: " ", text });
  const middle: DiffLine[] = [];
  const width = b.length + 1;
  if ((a.length + 1) * width > MAX_CELLS) {
    middle.push(...a.map((text): DiffLine => ({ op: "-", text })), ...b.map((text): DiffLine => ({ op: "+", text })));
  } else {
    // common[i, j] is the length of the longest common part of a from i and b from j.
    const common = new Int32Array((a.length + 1) * width);
    for (let i = a.length - 1; i >= 0; i--) {
      for (let j = b.length - 1; j >= 0; j--) {
        common[i * width + j] =
          a[i] === b[j] ? common[(i + 1) * width + j + 1] + 1 : Math.max(common[(i + 1) * width + j], common[i * width + j + 1]);
      }
    }
    let i = 0;
    let j = 0;
    while (i < a.length || j < b.length) {
      if (i < a.length && j < b.length && a[i] === b[j]) {
        middle.push(same(a[i]));
        i++;
        j++;
      } else if (i < a.length && (j === b.length || common[(i + 1) * width + j] >= common[i * width + j + 1])) {
        middle.push({ op: "-", text: a[i++] });
      } else {
        middle.push({ op: "+", text: b[j++] });
      }
    }
  }
  return [...before.slice(0, head).map(same), ...middle, ...before.slice(before.length - tail).map(same)];
}
