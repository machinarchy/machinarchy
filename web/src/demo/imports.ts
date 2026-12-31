// The import, the rights and the files of the demo. Files and rights are worked
// out from the other made-up things, so that the pages agree with each other.
import type { ConfigTaskItem, FileEntry, FileOfConfiguration, ImportDetail, ImportList, ImportNumberDetail, ImportRemoval, ImportSummary, RightsLine, RightsSubject } from "../api";
import * as data from "./data";

const text = (workers: string) => `name: shop

hosts:
  - name: web-01
    address: 203.0.113.11
    env: production
    tags: {role: web}

configs:
  - name: nginx-web
    items:
      - {id: nginx-package, type: package, name: nginx, state: present}
      - {id: site, type: file, path: /etc/nginx/conf.d/web.conf, mode: "0644", contentFile: web.conf}

assignments:
  - {name: web-nginx, config: nginx-web, env: production, targets: role=web, maxTargets: ${workers}}
`;
const site = (tls: boolean) => ({ name: "web.conf", text: `server {\n  listen 80;\n${tls ? "  listen 443 ssl;\n" : ""}}\n` });
const numbers: ImportNumberDetail[] = [
  {
    name: "shop",
    number: 2,
    createdAt: data.ago(5 * 60),
    createdBy: { userId: 2 },
    new: 0,
    changed: 2,
    source: { repository: "https://git.example.com/shop/servers", commit: "a3f9c21d5e10e7b77be0d1c4f2a9b8e6d3c1f0a5", path: "shop.yaml" },
    file: { name: "shop.yaml", text: text("10") },
    files: [site(true)],
    lines: [
      { action: "changed", kind: "config", name: "nginx-web", what: ["item site"], changes: ["+  listen 443 ssl;"] },
      { action: "changed", kind: "assignment", name: "web-nginx", env: "production", what: ["revision 2 instead of 1"] },
      { action: "same", kind: "host", name: "web-01", env: "production" },
    ],
  },
  {
    name: "shop",
    number: 1,
    createdAt: data.ago(35 * 24 * 60),
    createdBy: { userId: 1 },
    new: 2,
    changed: 0,
    file: { name: "shop.yaml", text: text("10") },
    files: [site(false)],
    lines: [
      { action: "taken", kind: "host", name: "web-01", env: "production" },
      { action: "new", kind: "config", name: "nginx-web" },
      { action: "new", kind: "assignment", name: "web-nginx", env: "production" },
    ],
  },
];
export const importNumber = (number: number) => numbers.find((n) => n.number === number);
export const importNumbers = numbers.map(({ name: _name, file: _file, files: _files, lines: _lines, ...n }) => n);

const web = data.someHosts().find((h) => h.metadata.name === "web-01")!;
const config = data.configurations.find((c) => c.name === "nginx-web")!;
const assignment = data.assignments.find((a) => a.name === "web-nginx")!;
const shop: ImportSummary = { id: data.idOf("import shop"), name: "shop", latest: importNumbers[0] };
export const importDetail: ImportDetail = {
  ...shop,
  things: [
    { kind: "host", id: web.metadata.id, name: "web-01", env: "production", existed: true },
    { kind: "config", id: config.id, name: config.name },
    { kind: "assignment", id: assignment.id, name: assignment.name, env: "production" },
  ],
};

/** What going back to number 1 would do, and what removing the import would. */
export const back: ImportList = {
  name: "shop",
  number: 3,
  changes: true,
  hash: "back",
  lines: [
    { action: "changed", kind: "config", name: config.name, what: ["item site"], changes: ["-  listen 443 ssl;"] },
    { action: "changed", kind: "assignment", name: assignment.name, env: "production", what: ["revision 3 instead of 2"] },
    { action: "same", kind: "host", name: "web-01", env: "production" },
  ],
};
export const removal: ImportRemoval = {
  name: "shop",
  hash: "remove",
  lines: importDetail.things!.map((t) => ({ kind: t.kind, name: t.name, env: t.env, action: t.existed ? "stays" : "goes", why: t.existed ? "it was there before the import" : undefined })),
};

/** All imports, or those that the asked things belong to. */
export function imports(query: URLSearchParams): ImportSummary[] {
  if (!query.has("kind")) return [shop];
  const holds = importDetail.things!.filter((t) => t.kind === query.get("kind") && query.getAll("thing").includes(t.id)).map((t) => t.id);
  return holds.length ? [{ ...shop, holds }] : [];
}

// ---- Files

const filesOf = (items: ConfigTaskItem[] = []) =>
  items.flatMap((i) => (i.type === "file" ? [i.spec as { path: string; mode?: string; content?: string }] : []));

export function files(hostId?: string | null): FileOfConfiguration[] {
  return data.configurations.flatMap((c) => {
    const revisions = data.revisions[c.id];
    const used = data.assignments.filter((a) => a.configurationId === c.id);
    const checks = used.flatMap((a) => (data.drifts[a.id].hosts ?? []).filter((h) => !hostId || h.hostId === hostId));
    if (hostId && checks.length === 0) return [];
    return filesOf(revisions[0].document?.items).map((spec): FileOfConfiguration => {
      const versions = revisions.filter((r) => filesOf(r.document?.items).some((f) => f.path === spec.path));
      return {
        path: spec.path,
        configurationId: c.id,
        configuration: c.name,
        latestVersion: c.latestRevision,
        environments: [{ environment: "production", versions: used.map((a) => a.revision), hosts: checks.length }],
        hosts: checks.length,
        state: checks.some((h) => h.state === "drift") ? "drift" : "compliant",
        checkedAt: data.ago(7),
        version: revisions[0].number!,
        text: spec.content,
        mode: spec.mode,
        changes: versions.map((r, at) => ({
          version: r.number!,
          change: at === versions.length - 1 ? "added" : "changed",
          at: r.createdAt!,
          by: Object.values(data.people).find((p) => p.id === r.createdBy)?.username,
        })),
      };
    });
  });
}
export const fileList = (hostId?: string | null): FileEntry[] =>
  files(hostId).map(({ path, configurationId, configuration, latestVersion, environments, hosts, state, checkedAt }) => ({ path, configurationId, configuration, latestVersion, environments, hosts, state, checkedAt }));

// ---- Rights

const everywhere = (role: string) => data.environments.map((e) => ({ environmentId: e.id, environment: e.name, role, from: "workspace" as const }));
export const rights: { items: RightsSubject[]; may: RightsLine[] } = {
  items: [
    ...Object.values(data.people).map(
      (p): RightsSubject => ({
        kind: "member",
        id: p.id,
        name: p.username,
        role: p.role,
        environments: everywhere(p.role).map((e) => (p.username === "petro" && e.environment === "staging" ? { ...e, role: "operator", from: "environment" as const } : e)),
      }),
    ),
    { kind: "token", id: 1, name: "ci", user: "maria", role: "operator", only: "import", environments: everywhere("operator") },
    { kind: "token", id: 2, name: "grafana", user: "olena", role: "reader", limited: true, environments: [{ environmentId: 3, environment: "staging", role: "reader", from: "token" }] },
  ],
  // The lines of internal/domain/rights.go, in short.
  may: [
    { text: "Sign in, see your own rights, and change your own password and second factor", needs: "reader", where: "workspace" },
    { text: "See hosts, runs, configurations and imports", needs: "reader", where: "workspace" },
    { text: "Add, change, move, check and remove hosts", needs: "operator", where: "environments" },
    { text: "Run commands and templates, cancel runs, and read what they printed", needs: "operator", where: "environments" },
    { text: "Put configurations on hosts: plan, apply, roll out, pause, promote and go back", needs: "operator", where: "environments" },
    { text: "Import a file, go back to an earlier one, and remove what it brought", needs: "operator", where: "environments" },
    { text: "Write configurations and publish new versions", needs: "operator", where: "somewhere" },
    { text: "Make, change and delete templates and workflows", needs: "operator", where: "workspace" },
    { text: "Approve or reject what waits for approval", needs: "owner", where: "workspace" },
    { text: "Invite and remove people, give roles and make API tokens", needs: "owner", where: "workspace" },
  ],
};
