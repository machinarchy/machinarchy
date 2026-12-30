// What people notice after an update, in up to three lines. Written by hand: the
// changelog is made from commits and is not for users. Before a release with
// something to notice, replace the lines and give them a new id, the day they
// were written. Without a new id nobody sees anything (CONTRIBUTING.md). Text
// between two ` is a command.
export const NEWS = {
  id: "2026-12-31",
  lines: [
    "A new server from `machinarchy server init` takes agents at port 9443, and there is no certificate to make for it.",
    "Signing in to a server with an IP address needs no certificate file: compare the fingerprint that the CLI shows.",
  ],
};
