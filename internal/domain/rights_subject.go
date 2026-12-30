package domain

import "errors"

// ErrRightsOfOthers: only an owner sees what somebody else may do.
var ErrRightsOfOthers = errors.New("only an owner sees the rights of others")

// Where a role in an environment comes from.
const (
	RightsFromWorkspace   = "workspace"
	RightsFromEnvironment = "environment"
	RightsFromToken       = "token"
)

// RightsInEnvironment is the role that counts in one environment.
type RightsInEnvironment struct {
	EnvironmentID int    `json:"environmentId"`
	Environment   string `json:"environment"`
	Role          Role   `json:"role" enums:"owner,operator,reader"`
	// From says where the role comes from: the workspace role, a role in this
	// environment, or the allow-list of a token.
	From string `json:"from" enums:"workspace,environment,token"`
}

// RightsSubject is a member or an API token and what it may do.
type RightsSubject struct {
	Kind string `json:"kind" enums:"member,token"`
	ID   int    `json:"id"`
	// Name is the member's user name or the token's name.
	Name string `json:"name"`
	// User is whose token it is; empty for a member.
	User string `json:"user,omitempty"`
	// Role is the role in the workspace. For a token limited to some
	// environments it is the most the token can have in one of them.
	Role Role `json:"role" enums:"owner,operator,reader"`
	// Only is what a token is made for; empty means everything its role allows.
	Only string `json:"only,omitempty" enums:"import"`
	// Limited says that a token is limited to the environments listed.
	Limited      bool                  `json:"limited,omitempty"`
	Environments []RightsInEnvironment `json:"environments"`
}

// RightsQuery selects who and where. Empty fields select everything that the
// caller may see.
type RightsQuery struct {
	Who         string
	Environment string
	Cursor      string
	Limit       int
}

// Bounds of a page of rights.
const (
	DefaultRightsPage = 100
	MaxRightsPage     = 500
)
