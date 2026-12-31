// The browser tab: what waits for you, and where you are. The title goes into the
// browser's history, so it holds only fixed words and a run's short ID: never a
// command, an argument or a name somebody typed.
const pages: Record<string, string> = {
  account: "Your account",
  approvals: "Approvals",
  assignments: "Assignments",
  cli: "Get the CLI",
  compliance: "Compliance",
  configurations: "Configurations",
  files: "Files",
  groups: "Groups",
  hosts: "Hosts",
  imports: "Imports",
  plans: "Plans",
  policies: "Policies",
  rollouts: "Rollouts",
  runs: "Runs",
  schedules: "Schedules",
  settings: "Settings",
  start: "Setup guide",
  templates: "Templates",
  words: "The words used here",
  workflows: "Workflows",
};

/** "(2) Hosts · Machinarchy". `own` is what the open page says about itself. */
export function pageTitle(pathname: string, waiting: number, own?: string): string {
  const page = own ?? (pathname === "/hosts/new" ? "Add a host" : pathname === "/settings/members" ? "Members" : pathname === "/account/two-factor" ? "Two-factor sign-in" : pages[pathname.split("/")[1] ?? ""]);
  return `${waiting > 0 ? `(${waiting}) ` : ""}${page ? `${page} · ` : ""}Machinarchy`;
}
