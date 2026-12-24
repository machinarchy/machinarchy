// Package production holds the files of one Machinarchy server for real use.
//
// It is a Go package only because `machinarchy server init` writes these same
// files (ADR-120), and go:embed cannot reach outside its own directory. People
// can also use them by hand: docs/operator/install.md.
package production

import "embed"

// Files are the Compose files and the settings of the server.
//
//go:embed docker-compose.yml first-start.yml this-computer.yml server.env
var Files embed.FS
