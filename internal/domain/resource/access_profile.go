// Package resource defines the managed resources, such as Hosts, Access
// Profiles, Operations and Configurations, with their rules and the interfaces
// the stores implement. It does no database or network work itself.
package resource

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

type ConnectorKind string
type AuthenticationMethod string

const (
	ConnectorSSH ConnectorKind = "ssh"
	// ConnectorAgent reaches the host through its enrolled machinarchy-agent
	// (ADR-057); the host is bound to the agent by a per-host enrolment token.
	ConnectorAgent           ConnectorKind        = "agent"
	AuthenticationPassword   AuthenticationMethod = "password"
	AuthenticationPrivateKey AuthenticationMethod = "private-key"
)

type SecretReference struct {
	ID      string `json:"id"`
	Version uint64 `json:"version"`
}

type AccessProfileSpec struct {
	Connector      ConnectorKind        `json:"connectorKind"`
	Username       string               `json:"username"`
	Authentication AuthenticationMethod `json:"authenticationMethod"`
	Credential     SecretReference      `json:"credential"`
	Enabled        bool                 `json:"enabled"`
	// HostKeyPolicy and HostCertificateAuthorities decide how the hosts that
	// use this profile become trusted (see hostkeys.go).
	HostKeyPolicy              HostKeyPolicy `json:"hostKeyPolicy,omitempty"`
	HostCertificateAuthorities []string      `json:"hostCertificateAuthorities,omitempty"`
	// Execution configures detached runs on the profile's hosts.
	Execution *ExecutionSettings `json:"execution,omitempty"`
}

type AccessProfileRevision struct {
	ProfileID   ID                 `json:"profileId"`
	WorkspaceID domain.WorkspaceID `json:"workspaceId"`
	Revision    uint64             `json:"revision"`
	Spec        AccessProfileSpec  `json:"spec"`
	Checksum    string             `json:"checksum"`
	CreatedAt   time.Time          `json:"createdAt"`
	CreatedBy   int                `json:"createdBy"`
}

type AccessProfile struct {
	ID              ID                 `json:"id"`
	WorkspaceID     domain.WorkspaceID `json:"workspaceId"`
	Name            string             `json:"name"`
	Description     string             `json:"description,omitempty"`
	CurrentRevision uint64             `json:"currentRevision"`
	CreatedAt       time.Time          `json:"createdAt"`
	UpdatedAt       time.Time          `json:"updatedAt"`
	CreatedBy       int                `json:"createdBy"`
	DeletedAt       *time.Time         `json:"deletedAt,omitempty"`
}

var (
	ErrAccessProfileNotFound = errors.New("access profile not found")
	// ErrDefaultAccessNeedsKey refuses an entry with a password as what new hosts
	// get by themselves (ADR-128 §7): it goes to whatever answers at the address.
	ErrDefaultAccessNeedsKey = errors.New("an access entry with a password cannot be the default of an environment: the password would go to whatever answers at the address of a new host")
	// ErrDefaultAccessInUse refuses to remove an entry that is a default.
	ErrDefaultAccessInUse = errors.New("this access entry is the default of an environment; choose another one there first: machinarchy envs update NAME --no-access")
)

// MayBeDefault reports whether new hosts may get the entry by themselves.
func (s AccessProfileSpec) MayBeDefault() bool {
	return s.Connector == ConnectorAgent || s.Connector == ConnectorSSH && s.Authentication == AuthenticationPrivateKey
}

func NewAccessProfile(workspaceID domain.WorkspaceID, name, description string, spec AccessProfileSpec, actor int, now time.Time) (*AccessProfile, AccessProfileRevision, error) {
	id, err := NewResourceID()
	if err != nil {
		return nil, AccessProfileRevision{}, err
	}
	profile := &AccessProfile{ID: id, WorkspaceID: workspaceID, Name: strings.TrimSpace(name), Description: strings.TrimSpace(description), CurrentRevision: 1, CreatedAt: now.UTC(), UpdatedAt: now.UTC(), CreatedBy: actor}
	revision := AccessProfileRevision{ProfileID: id, WorkspaceID: workspaceID, Revision: 1, Spec: spec, CreatedAt: now.UTC(), CreatedBy: actor}
	if err := profile.Validate(); err != nil {
		return nil, AccessProfileRevision{}, err
	}
	if err := revision.Validate(); err != nil {
		return nil, AccessProfileRevision{}, err
	}
	return profile, revision, nil
}

func (p AccessProfile) Validate() error {
	if p.ID.Validate() != nil || p.WorkspaceID <= 0 || p.CurrentRevision == 0 || strings.TrimSpace(p.Name) == "" || len(p.Name) > 128 || len(p.Description) > 512 || p.CreatedBy <= 0 {
		return fmt.Errorf("%w: invalid Access Profile metadata", ErrInvalidResource)
	}
	return nil
}
func (r AccessProfileRevision) Validate() error {
	if r.ProfileID.Validate() != nil || r.WorkspaceID <= 0 || r.Revision == 0 || r.CreatedBy <= 0 || r.CreatedAt.IsZero() {
		return fmt.Errorf("%w: invalid Access Profile revision", ErrInvalidResource)
	}
	if len(r.Checksum) > 0 && len(r.Checksum) != 64 {
		return fmt.Errorf("%w: invalid Access Profile checksum", ErrInvalidResource)
	}
	if r.Spec.Connector == ConnectorAgent {
		// The agent authenticates itself: no username, credential, host keys
		// or SSH execution settings (ADR-057).
		s := r.Spec
		if s.Username != "" || s.Authentication != "" || s.Credential != (SecretReference{}) || s.HostKeyPolicy != "" ||
			len(s.HostCertificateAuthorities) > 0 || s.Execution != nil {
			return fmt.Errorf("%w: an agent Access Profile takes no username, credential, host-key or execution settings", ErrInvalidResource)
		}
		return nil
	}
	if r.Spec.Connector != ConnectorSSH || strings.TrimSpace(r.Spec.Username) == "" || len(r.Spec.Username) > 255 || r.Spec.Credential.ID == "" || r.Spec.Credential.Version == 0 {
		return fmt.Errorf("%w: invalid Access Profile revision", ErrInvalidResource)
	}
	if r.Spec.Authentication != AuthenticationPassword && r.Spec.Authentication != AuthenticationPrivateKey {
		return fmt.Errorf("%w: unsupported Access Profile authentication method", ErrInvalidResource)
	}
	if err := r.Spec.Execution.validate(); err != nil {
		return err
	}
	if err := r.Spec.validateHostKeys(); err != nil {
		return err
	}
	return nil
}

func (p *AccessProfile) NextRevision(expected uint64, spec AccessProfileSpec, actor int, now time.Time) (AccessProfileRevision, error) {
	if p == nil || p.CurrentRevision != expected {
		return AccessProfileRevision{}, ErrConflict
	}
	r := AccessProfileRevision{ProfileID: p.ID, WorkspaceID: p.WorkspaceID, Revision: expected + 1, Spec: spec, CreatedAt: now.UTC(), CreatedBy: actor}
	if err := r.Validate(); err != nil {
		return AccessProfileRevision{}, err
	}
	p.CurrentRevision = r.Revision
	p.UpdatedAt = now.UTC()
	return r, nil
}
