# API reference

`swagger.json` and `swagger.yaml` describe the HTTP API (OpenAPI 2.0). They
are generated from the handler annotations; do not edit them by hand.

```sh
make api-docs   # regenerate both files (needs swag, see ../development/prerequisites.md)
```

- The server embeds `swagger.json` (`docs/embed.go`). When
  `MACHINARCHY_API_DOCS_ENABLED` is on, it serves it at `/openapi.json` and an
  interactive reference at `/scalar`.
- `TestOpenAPISpecCoversEveryRoute` fails when a registered route is missing
  from `swagger.json`, so regenerate it after changing a handler.
- For a guided tour of the API through the CLI, see
  [the CLI user guide](../cli/user-full-guide.md).

## Targeting host groups

`targets.groups` on `/api/v1/managed/operations/preview` and
`/api/v1/managed/operations` takes up to 10 Host Group names or IDs
([ADR-071](../adr/ADR-071-named-host-groups.md)). The targets are the union of
the groups' members, narrowed by `selector` when set, plus `include`, minus
`exclude`. `groups` cannot be combined with `all`. An unknown group is refused
with 400. `GET /api/v1/managed/hosts?group=NAME` lists one group's members,
narrowed by `selector`.

A server without group support ignores these fields and can select more than
you asked for. A client that sends them must:

- require the preview response to echo the `groups` it sent;
- submit with `expectTargetsHash` from that preview, so a replica that drops
  `groups` fails with `targets_changed`;
- read the group (`GET /api/v1/managed/groups/{id}`, 404 on an older server)
  before filtering the Host list by it.
