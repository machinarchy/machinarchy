package shared

import (
	"context"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// People names the accounts the server gives as numbers. It asks once, and
// only when a number has to be shown: the members, which an owner signed in
// with a password may list, else the caller's own account. An account it
// cannot name stays "user N".
type People struct {
	ctx    context.Context
	f      *cli.Factory
	client any
	names  map[int]string
}

// NewPeople names accounts for one command.
func NewPeople(ctx context.Context, f *cli.Factory, client any) *People {
	return &People{ctx: ctx, f: f, client: client}
}

// Name is the username of an account.
func (p *People) Name(id int) string {
	if id > 0 && p.names == nil {
		p.names = p.read()
	}
	if name := p.names[id]; name != "" {
		return sanitize.Line(name)
	}

	return fmt.Sprintf("user %d", id)
}

// Known is the username of an account, empty when the caller may not know it.
func (p *People) Known(id int) string {
	if name := p.Name(id); name != fmt.Sprintf("user %d", id) {
		return name
	}

	return ""
}

// Actor is who did something: a person, their API token, or the server.
func (p *People) Actor(a api.PlanActor) string {
	switch {
	case a.APITokenID != 0:
		return fmt.Sprintf("%s with API token %d", p.Name(a.UserID), a.APITokenID)
	case a.UserID != 0:
		return p.Name(a.UserID)
	}

	return "the server"
}

func (p *People) read() map[int]string {
	names := map[int]string{}
	if owner, err := p.f.OwnerClient(); err == nil {
		if members, ok := owner.(interface {
			ListMembers(ctx context.Context) ([]api.Member, error)
		}); ok {
			if list, err := members.ListMembers(p.ctx); err == nil {
				for _, member := range list {
					names[member.ID] = member.Username
				}

				return names
			}
		}
	}
	if auth, ok := p.client.(api.AuthClient); ok {
		if me, err := auth.Me(p.ctx); err == nil {
			names[me.ID] = me.Username
		}
	}

	return names
}
