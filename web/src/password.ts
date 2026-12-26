// The server's length rule (validPassword): it counts bytes, not characters.
const MIN_BYTES = 12;
const MAX_BYTES = 72;

/** What is wrong with a new password, as far as that can be told without the server, which checks all of it again. */
export function passwordSlip(next: string, again: string): string {
  const bytes = new TextEncoder().encode(next).length;
  if (bytes < MIN_BYTES) return "The new password needs at least 12 characters.";
  if (bytes > MAX_BYTES) return "The new password can have at most 72 bytes. Letters outside English and emoji take 2 to 4 each.";
  return next === again ? "" : "The new passwords are not the same.";
}

export const passwordRules =
  "12 to 72 characters (letters outside English and emoji count as 2 to 4); a few random words work well. Not a common password, one repeated character or a run like 123456789012, and without your username or the name in your email address.";
