package secrets

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// awayFixture is a database that refuses one of the reads.
type awayFixture struct {
	*bindingFixture
	away string
}

func (f *awayFixture) refuse(read string) error {
	if read == f.away {
		return errors.New("connection refused")
	}
	return nil
}

func (f *awayFixture) GetAccessProfile(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.AccessProfile, error) {
	if err := f.refuse("profile"); err != nil {
		return nil, err
	}
	return f.bindingFixture.GetAccessProfile(ctx, w, id)
}

func (f *awayFixture) GetAccessProfileRevision(ctx context.Context, w domain.WorkspaceID, id resource.ID, n uint64) (*resource.AccessProfileRevision, error) {
	if err := f.refuse("revision"); err != nil {
		return nil, err
	}
	return f.bindingFixture.GetAccessProfileRevision(ctx, w, id, n)
}

func (f *awayFixture) GetHost(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.Host, error) {
	if err := f.refuse("host"); err != nil {
		return nil, err
	}
	return f.bindingFixture.GetHost(ctx, w, id)
}

func (f *awayFixture) GetOperation(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.Operation, error) {
	if err := f.refuse("operation"); err != nil {
		return nil, err
	}
	return f.bindingFixture.GetOperation(ctx, w, id)
}

// A database that does not answer refuses the credential like any other
// failure, and only then says that asking again may work.
func TestOnlyADatabaseOutageIsMarkedAsOne(t *testing.T) {
	fixture := newBindingFixture(t)
	operation, err := resource.NewOperation(fixture.profile.WorkspaceID, resource.ActorRef{UserID: 1}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{{HostID: fixture.host.Metadata.ID, HostGeneration: fixture.host.Metadata.Generation,
			DisplayName: fixture.host.Metadata.Name, AccessProfileID: fixture.profile.ID, AccessProfileRevision: 1}},
		Task: resource.ExecTask([]string{"true"}, false, 30), Concurrency: 1}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fixture.operation = operation
	reader := &awayFixture{bindingFixture: fixture}
	authorizer, err := NewProfileAuthorizer(reader, WorkloadDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	request := ResolutionRequest{WorkloadID: WorkloadDispatcher, Ref: Ref{ID: "ssh-secret", Version: 3}, Purpose: PurposeSSHCredential,
		WorkspaceID: fixture.profile.WorkspaceID, AccessProfileID: string(fixture.profile.ID), AccessProfileRevision: 1,
		HostID: string(fixture.host.Metadata.ID), OperationID: string(operation.ID)}
	service := &Service{authorizer: authorizer}
	for _, away := range []string{"profile", "revision", "host", "operation"} {
		reader.away = away
		value, err := service.Resolve(t.Context(), request)
		if value != nil || !errors.Is(err, ErrUnauthorized) || !errors.Is(err, resource.ErrNoAnswer) {
			t.Errorf("%s away: %q, %v", away, value, err)
		}
	}
	reader.away = ""
	for name, change := range map[string]func(*ResolutionRequest){
		"unknown entry":  func(r *ResolutionRequest) { r.AccessProfileID = r.HostID },
		"unknown host":   func(r *ResolutionRequest) { r.HostID = r.AccessProfileID },
		"other secret":   func(r *ResolutionRequest) { r.Ref.Version++ },
		"no such run":    func(r *ResolutionRequest) { r.OperationID = r.HostID },
		"wrong workload": func(r *ResolutionRequest) { r.WorkspaceID++ },
	} {
		denied := request
		change(&denied)
		if _, err := service.Resolve(t.Context(), denied); !errors.Is(err, ErrUnauthorized) || errors.Is(err, resource.ErrNoAnswer) {
			t.Errorf("%s: %v, want a final refusal", name, err)
		}
	}
}
