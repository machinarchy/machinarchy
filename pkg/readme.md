# Shared packages

Code kept apart from the application's services so it can be read and tested on its own.

| Package | What it does |
|---|---|
| [`crypto`](crypto/) | AES-256-GCM encryption and key derivation |
| [`netpolicy`](netpolicy/) | which network destinations outbound connections may reach |
| [`sshclient`](sshclient/) | SSH connections with host key checks and a connection pool |

`netpolicy` and `sshclient` use the shared types of `internal/domain`, so they are not usable outside this module. Add no other dependency on `internal` from this tree.
