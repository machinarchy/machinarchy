# HTTP API v1

[`router.go`](router.go) registers the routes; each folder holds the handlers of one area.

| Folder | Serves |
|---|---|
| [`agents`](agents/) | enrolled host agents |
| [`audit`](audit/) | the audit trail |
| [`auth`](auth/) | sign-up, login and sessions |
| [`configuration`](configuration/) | runtime settings (`/runtime-config`), not host configuration |
| [`environments`](environments/) | environments |
| [`managedresource`](managedresource/) | managed Hosts, Access Profiles, Operations, groups, schedules, host Configurations |
| [`members`](members/) | workspace members and roles |
| [`secret`](secret/) | the Secret Store |
| [`tokens`](tokens/) | API tokens |

Handler annotations generate the [API reference](../../../../docs/api/README.md); run `make api-docs` after changing them. See also the [architecture guide](../../../../docs/developer/architecture.md).
