// visible spells out control and formatting characters and those that show nothing
// (fillers, variation selectors, the empty Braille pattern), which could make the
// text look like something other than what it is.
export function visible(text: string): string {
  return text.replace(/(?![\n\t])[\p{Cc}\p{Cf}\p{Default_Ignorable_Code_Point}\u2028\u2029\u2800]/gu, (c) => `\\u{${c.codePointAt(0)!.toString(16)}}`);
}
