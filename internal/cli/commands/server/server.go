// Package server implements `machinarchy server init`, which sets up a server
// on this computer with Docker (ADR-120). It is the only package of the CLI
// that starts docker. After the start it talks to the server through the
// public API, like every other command.
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/netip"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/platform/buildinfo"
)

// computer is what the command needs to know from the computer it runs on.
// Tests replace parts of it.
type computer struct {
	goos    string
	version string
	// portTaken reports whether another program listens on the port.
	portTaken func(ctx context.Context, port int) bool
	// freeSpace is the number of bytes left where path is; 0 when unknown.
	freeSpace func(path string) uint64
	// ownAddress is the address other computers most likely use; "" when
	// unknown.
	ownAddress func() string
	lookup     func(ctx context.Context, name string) ([]netip.Addr, error)
	login      func(ctx context.Context, e api.Endpoint, name, password string) (*api.LoginResult, error)
	// random returns n random bytes in hexadecimal.
	random func(n int) string
	// pause is the time between two tries of something that needs a moment.
	pause time.Duration
}

func thisComputer() computer {
	return computer{
		goos: runtime.GOOS, version: buildinfo.Version,
		portTaken: portTaken, freeSpace: freeSpace, ownAddress: ownAddress,
		lookup: func(ctx context.Context, name string) ([]netip.Addr, error) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()

			return net.DefaultResolver.LookupNetIP(ctx, "ip", name)
		},
		login: api.Login,
		random: func(n int) string {
			data := make([]byte, n)
			_, _ = rand.Read(data) // never fails (Go 1.24)

			return hex.EncodeToString(data)
		},
		pause: 2 * time.Second,
	}
}

// NewServerCommand builds `machinarchy server`.
func NewServerCommand(factory *cli.Factory) *cobra.Command {
	return newServerCommand(factory, thisComputer())
}

func newServerCommand(factory *cli.Factory, pc computer) *cobra.Command {
	command := &cobra.Command{
		Use:     "server",
		Short:   "Set up a Machinarchy server on this computer",
		Example: "  machinarchy server init",
	}
	command.AddCommand(newInitCommand(factory, pc))

	return command
}
