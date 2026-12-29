package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// envFixture has a staging and a production environment, one managed host in
// each, and a workspace reader who is operator in staging only (ADR-111).
type envFixture struct {
	*managedFixture
	staging, production *domain.Environment
	stagingHost         resource.ID
	productionHost      resource.ID
	member              domain.Principal
}

func newEnvFixture(t *testing.T) *envFixture {
	t.Helper()
	return newEnvFixtureOn(t, newManagedFixture(t))
}

func newEnvFixtureOn(t *testing.T, managed *managedFixture) *envFixture {
	t.Helper()
	ctx := context.Background()
	f := &envFixture{managedFixture: managed}
	defaultHost := approvalHosts(t, f.managedFixture, 1)[0]
	current, err := f.service.GetHost(ctx, f.owner, defaultHost)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"staging", "production"} {
		environment := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: name}
		if err = f.stores.Environments.CreateEnvironment(ctx, environment); err != nil {
			t.Fatal(err)
		}
		host, err := f.service.CreateHostInEnvironment(ctx, f.owner, environment.ID, name+"-1", nil, current.Spec)
		if err != nil {
			t.Fatal(err)
		}
		if name == "staging" {
			f.staging, f.stagingHost = environment, host.Metadata.ID
		} else {
			f.production, f.productionHost = environment, host.Metadata.ID
		}
	}
	f.member = f.reader
	f.member.EnvironmentRoles = map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	return f
}

// wantMissing checks that err refuses naming exactly the given environments.
func wantMissing(t *testing.T, what string, err error, names ...string) {
	t.Helper()
	var denied *domain.EnvironmentRoleError
	if !errors.As(err, &denied) || !errors.Is(err, domain.ErrPermissionDenied) || len(denied.Names) != len(names) {
		t.Fatalf("%s = %v, want a refusal naming %v", what, err, names)
	}
	for i, name := range names {
		if denied.Names[i] != name {
			t.Fatalf("%s names %v, want %v", what, denied.Names, names)
		}
	}
}

func TestEnvironmentRoleHostChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	spec := resource.HostSpec{Presence: resource.PresenceManaged, AccessTarget: resource.HostAccessTarget{Endpoint: "192.0.2.20:22"}}

	if _, err := s.CreateHostInEnvironment(ctx, f.member, f.staging.ID, "new-staging", nil, spec); err != nil {
		t.Fatalf("create in the environment with a role = %v", err)
	}
	_, err := s.CreateHostInEnvironment(ctx, f.member, f.production.ID, "new-production", nil, spec)
	wantMissing(t, "create in production", err, "production")
	// The default environment is reached through the workspace role alone.
	_, err = s.CreateHostInEnvironment(ctx, f.member, 0, "new-default", nil, spec)
	wantMissing(t, "create in default", err, "default")
	if _, err = s.CreateHostInEnvironment(ctx, f.reader, f.staging.ID, "x", nil, spec); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("a reader without the role = %v", err)
	}

	staged, err := s.GetHost(ctx, f.owner, f.stagingHost)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateHost(ctx, f.member, f.stagingHost, staged.Metadata.Revision, staged.Metadata.Generation, staged.Spec); err != nil {
		t.Fatalf("update in staging = %v", err)
	}
	prod, _ := s.GetHost(ctx, f.owner, f.productionHost)
	wantMissing(t, "update in production", s.UpdateHost(ctx, f.member, f.productionHost, prod.Metadata.Revision, prod.Metadata.Generation, prod.Spec), "production")
	wantMissing(t, "label in production", second(s.SetHostLabels(ctx, f.member, f.productionHost, prod.Metadata.Revision, map[string]string{"a": "b"})), "production")
	wantMissing(t, "delete in production", s.DeleteHost(ctx, f.member, f.productionHost, prod.Metadata.Revision), "production")
	staged, _ = s.GetHost(ctx, f.owner, f.stagingHost)
	if _, err = s.SetHostLabels(ctx, f.member, f.stagingHost, staged.Metadata.Revision, map[string]string{"a": "b"}); err != nil {
		t.Fatalf("label in staging = %v", err)
	}

	// A move needs the role in both environments; nothing moves when it is refused.
	staged, _ = s.GetHost(ctx, f.owner, f.stagingHost)
	wantMissing(t, "move to production", s.UpdateHostInEnvironment(ctx, f.member, f.stagingHost, staged.Metadata.Revision, staged.Metadata.Generation, f.production.ID, staged.Spec), "production")
	wantMissing(t, "move out of production", s.UpdateHostInEnvironment(ctx, f.member, f.productionHost, prod.Metadata.Revision, prod.Metadata.Generation, f.staging.ID, prod.Spec), "production")
	if after, _ := s.GetHost(ctx, f.owner, f.stagingHost); after.Metadata.EnvironmentID != f.staging.ID {
		t.Fatalf("a refused move changed the environment to %d", after.Metadata.EnvironmentID)
	}
	if err = s.DeleteHost(ctx, f.member, f.stagingHost, staged.Metadata.Revision); err != nil {
		t.Fatalf("delete in staging = %v", err)
	}

	// A role in production as well makes the move possible.
	both := f.member
	both.EnvironmentRoles = map[int]domain.Role{f.staging.ID: domain.RoleOperator, f.production.ID: domain.RoleOperator}
	if err = s.UpdateHostInEnvironment(ctx, both, f.productionHost, prod.Metadata.Revision, prod.Metadata.Generation, f.staging.ID, prod.Spec); err != nil {
		t.Fatalf("move with both roles = %v", err)
	}
}

func TestEnvironmentRoleBatchCreate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	spec := resource.HostSpec{Presence: resource.PresenceManaged, AccessTarget: resource.HostAccessTarget{Endpoint: "192.0.2.21:22"}}
	result, err := f.service.CreateHostsBatch(ctx, f.member, []HostCreate{
		{Name: "b-staging", EnvironmentID: f.staging.ID, Spec: spec},
		{Name: "b-production", EnvironmentID: f.production.ID, Spec: spec},
	}, false)
	if err != nil || result.Created != 1 || result.Results[0].Status != BatchCreated ||
		result.Results[1].Status != BatchForbidden || result.Results[1].Error != "permission denied in environment: production" {
		t.Fatalf("batch = %+v, %v", result, err)
	}
}

func TestEnvironmentRoleRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service

	if _, err := s.SubmitOperation(ctx, f.member, []resource.ID{f.stagingHost}, run("uptime")); err != nil {
		t.Fatalf("run in staging = %v", err)
	}
	queued := len(queuedIDs(t, f.managedFixture))
	_, err := s.SubmitOperation(ctx, f.member, []resource.ID{f.stagingHost, f.productionHost}, run("uptime"))
	wantMissing(t, "run over staging and production", err, "production")
	if len(queuedIDs(t, f.managedFixture)) != queued {
		t.Fatal("a refused run must not queue anything")
	}
	_, err = s.SubmitOperation(ctx, f.member, []resource.ID{f.productionHost}, run("uptime"))
	wantMissing(t, "run in production", err, "production")

	// A rule is refused as a whole; the host of the other environment is not skipped.
	_, err = s.SubmitOperationForRule(ctx, f.member, domain.TargetRule{All: true}, "", run("uptime"))
	wantMissing(t, "rule over every environment", err, "default", "production")
	if _, err = s.SubmitOperationForRule(ctx, f.member, domain.TargetRule{Selector: "environment=staging"}, "", run("uptime")); err != nil {
		t.Fatalf("rule over staging = %v", err)
	}

	if _, err = s.SubmitOperation(ctx, f.reader, []resource.ID{f.stagingHost}, run("uptime")); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("a reader without a role = %v", err)
	}
	// A reader environment role never raises anything.
	readerOnly := f.reader
	readerOnly.EnvironmentRoles = map[int]domain.Role{f.staging.ID: domain.RoleReader}
	if _, err = s.SubmitOperation(ctx, readerOnly, []resource.ID{f.stagingHost}, run("uptime")); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("a reader role in staging = %v", err)
	}
	// An API token never takes environment roles.
	token := f.member
	token.APITokenID = 9
	if _, err = s.SubmitOperation(ctx, token, []resource.ID{f.stagingHost}, run("uptime")); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("token run = %v", err)
	}
	// A workspace operator is unaffected.
	if _, err = s.SubmitOperation(ctx, f.operator, []resource.ID{f.stagingHost, f.productionHost}, run("uptime")); err != nil {
		t.Fatalf("workspace operator = %v", err)
	}
}

func TestEnvironmentRoleSavedWork(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service

	stagingRule := domain.TargetRule{Selector: "environment=staging"}
	spec := scheduleSpec([]string{"echo", "hi"})
	spec.Targets, spec.MaxTargets = &stagingRule, 5
	if _, err := s.CreateSchedule(ctx, f.member, "staging-nightly", spec, ""); err != nil {
		t.Fatalf("schedule over staging = %v", err)
	}
	allRule := domain.TargetRule{All: true}
	spec.Targets = &allRule
	_, err := s.CreateSchedule(ctx, f.member, "all-nightly", spec, "")
	wantMissing(t, "schedule over every environment", err, "default", "production")
	_, err = s.CreateSchedule(ctx, f.member, "prod-nightly", scheduleSpec([]string{"echo", "hi"}, f.productionHost), "")
	wantMissing(t, "schedule on a production host", err, "production")

	configuration, err := s.CreateConfiguration(ctx, f.operator, "motd", fileDocument("motd"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	assignment := detect(configuration.ID, 1, 5)
	assignment.Targets = stagingRule
	if _, err = s.CreateConfigAssignment(ctx, f.member, "staging-motd", assignment, ""); err != nil {
		t.Fatalf("assignment over staging = %v", err)
	}
	assignment.Targets = domain.TargetRule{All: true}
	_, err = s.CreateConfigAssignment(ctx, f.member, "all-motd", assignment, "")
	wantMissing(t, "assignment over every environment", err, "default", "production")
	if _, err = s.CreateConfigAssignment(ctx, f.reader, "reader-motd", assignment, ""); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("assignment by a reader = %v", err)
	}
}

// A token limited to some environments sees only them and runs only in them
// (ADR-111 §5); everything else about it answers as if it did not exist.
func TestScopedTokenHostsAndRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	token := f.operator // a workspace operator token, limited to staging
	token.APITokenID = 9
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator}

	page, err := s.ListHosts(ctx, token, HostQuery{})
	if err != nil || len(page.Items) != 1 || page.Items[0].Metadata.ID != f.stagingHost {
		t.Fatalf("list = %+v, %v; want only the staging host", page, err)
	}
	// A selector cannot bring a hidden host back.
	page, err = s.ListHosts(ctx, token, HostQuery{Selector: "environment=production"})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("selector list = %+v, %v; want none", page, err)
	}
	if _, err = s.GetHostDetail(ctx, token, f.stagingHost); err != nil {
		t.Fatalf("get in staging = %v", err)
	}
	if _, err = s.GetHostDetail(ctx, token, f.productionHost); !errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("get in production = %v, want not found", err)
	}
	if _, err = s.SubmitOperation(ctx, token, []resource.ID{f.stagingHost}, run("uptime")); err != nil {
		t.Fatalf("run in staging = %v", err)
	}
	_, err = s.SubmitOperation(ctx, token, []resource.ID{f.productionHost}, run("uptime"))
	if !errors.Is(err, resource.ErrHostNotFound) || strings.Contains(err.Error(), "production") {
		t.Fatalf("run in production = %v, want a plain not found that names nothing", err)
	}
	_, err = s.SubmitOperation(ctx, token, []resource.ID{f.stagingHost, f.productionHost}, run("uptime"))
	if !errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("run over both = %v, want not found", err)
	}
	// A page of one is still filled from later pages when hidden hosts come first.
	page, err = s.ListHosts(ctx, token, HostQuery{Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].Metadata.ID != f.stagingHost {
		t.Fatalf("limit 1 list = %+v, %v; want the staging host", page, err)
	}
	// A rule resolves over the listed environments only: --all runs on staging.
	op, err := s.SubmitOperationForRule(ctx, token, domain.TargetRule{All: true}, "", run("uptime"))
	if err != nil || len(op.Status.Targets) != 1 || op.Status.Targets[0].Spec.HostID != f.stagingHost {
		t.Fatalf("rule over every environment = %+v, %v; want a run on the staging host only", op, err)
	}

	// A reader role in staging reads but does not run; a change of host needs the role too.
	reader := token
	reader.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleReader}
	if _, err = s.GetHostDetail(ctx, reader, f.stagingHost); err != nil {
		t.Fatalf("reader get = %v", err)
	}
	if _, err = s.SubmitOperation(ctx, reader, []resource.ID{f.stagingHost}, run("uptime")); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("reader run = %v", err)
	}
	if _, err = s.CheckHost(ctx, token, f.productionHost); err == nil {
		t.Fatal("a scoped token must not check a host of another environment")
	}
	if err = s.requireHostIn(ctx, token, domain.PermissionInventoryWrite, f.productionHost); !errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("write check on a hidden host = %v, want not found", err)
	}
}

// A token limited to some environments reads only the runs whose Hosts are all
// in its environments (ADR-111 §5); every other run is not found, and a list
// page is never short while a cursor remains.
func TestScopedTokenReadsRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	token := f.operator
	token.APITokenID = 9
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator}

	staged, err := s.SubmitOperation(ctx, f.owner, []resource.ID{f.stagingHost}, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	var hidden []resource.ID
	for range 3 { // newer than the staging run, so hidden runs come first
		op, err := s.SubmitOperation(ctx, f.owner, []resource.ID{f.productionHost}, run("uptime"))
		if err != nil {
			t.Fatal(err)
		}
		hidden = append(hidden, op.ID)
	}
	mixed, err := s.SubmitOperation(ctx, f.owner, []resource.ID{f.stagingHost, f.productionHost}, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	hidden = append(hidden, mixed.ID)

	page, err := s.ListOperations(ctx, token, resource.OperationListFilter{Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != staged.ID {
		t.Fatalf("limit 1 list = %+v, %v; want only the staging run", page, err)
	}
	if page, err = s.ListOperations(ctx, token, resource.OperationListFilter{}); err != nil || len(page.Items) != 1 || page.NextCursor != "" {
		t.Fatalf("list = %+v, %v; want only the staging run", page, err)
	}
	got, err := s.GetOperation(ctx, token, staged.ID)
	if err != nil {
		t.Fatalf("get in staging = %v", err)
	}
	if len(got.Spec.Task.Argv()) == 0 {
		t.Fatal("an operator token must see the arguments")
	}
	if _, err = s.TargetOutput(ctx, token, staged.ID, f.stagingHost, resource.StreamStdout, 0); err != nil {
		t.Fatalf("output in staging = %v", err)
	}
	for _, id := range hidden {
		if _, err = s.GetOperation(ctx, token, id); !errors.Is(err, resource.ErrOperationNotFound) {
			t.Fatalf("get of a run touching production = %v, want not found", err)
		}
	}
	// Not found for the output of a hidden run, and of a hidden Host of a mixed run.
	if _, err = s.TargetOutput(ctx, token, hidden[0], f.productionHost, resource.StreamStdout, 0); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Fatalf("output of a hidden run = %v, want not found", err)
	}
	if _, err = s.TargetOutput(ctx, token, mixed.ID, f.stagingHost, resource.StreamStdout, 0); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Fatalf("output of a mixed run = %v, want not found", err)
	}

	// A reader role sees state but no arguments or output.
	reader := token
	reader.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleReader}
	got, err = s.GetOperation(ctx, reader, staged.ID)
	if err != nil || len(got.Spec.Task.Argv()) != 0 {
		t.Fatalf("reader get = %+v, %v; want no arguments", got, err)
	}
	if _, err = s.TargetOutput(ctx, reader, staged.ID, f.stagingHost, resource.StreamStdout, 0); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("reader output = %v, want permission denied", err)
	}

	// A token of an unrelated environment list sees nothing at all.
	none := token
	none.TokenEnvironments = map[int]domain.Role{}
	if page, err = s.ListOperations(ctx, none, resource.OperationListFilter{}); err != nil || len(page.Items) != 0 {
		t.Fatalf("empty scope list = %+v, %v", page, err)
	}

	// A deleted Host hides its run: it can no longer be placed in an environment.
	for _, id := range []resource.ID{staged.ID, mixed.ID} { // an active run blocks the deletion
		if _, err = s.CancelOperation(ctx, f.owner, id); err != nil {
			t.Fatalf("cancel = %v", err)
		}
	}
	if err = s.DeleteHost(ctx, f.owner, f.stagingHost, mustRevision(t, f, f.stagingHost)); err != nil {
		t.Fatalf("delete host = %v", err)
	}
	if _, err = s.GetOperation(ctx, token, staged.ID); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Fatalf("get after the Host is deleted = %v, want not found", err)
	}
}

func mustRevision(t *testing.T, f *envFixture, id resource.ID) uint64 {
	t.Helper()
	host, err := f.service.GetHost(context.Background(), f.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	return host.Metadata.Revision
}

// A token limited to some environments previews, hashes and runs a rule over
// its own environments only, and nothing of the others shows (ADR-112 §1).
func TestScopedTokenRuleSeesOnlyListedEnvironments(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	token := f.operator
	token.APITokenID = 9
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	group, err := s.CreateHostGroup(ctx, f.owner, "everything", resource.HostGroupSpec{Selector: "environment in (staging,production)"})
	if err != nil {
		t.Fatal(err)
	}
	rules := map[string]domain.TargetRule{
		"all":      {All: true},
		"include":  {Include: []string{"staging-1", "production-1"}},
		"groups":   {Groups: []string{group.Name}},
		"selector": {Selector: "environment in (staging,production)"},
	}
	for name, rule := range rules {
		set, err := s.PreviewTargets(ctx, token, rule)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(set.Matched) != 1 || set.Matched[0].Metadata.ID != f.stagingHost || len(set.Excluded) != 0 {
			t.Fatalf("%s: matched %d, excluded %d; want the staging host only", name, len(set.Matched), len(set.Excluded))
		}
		body, _ := json.Marshal(set)
		// The name the caller typed comes back as an unknown include, nothing else of it.
		if strings.Contains(string(body), string(f.productionHost)) || (name != "include" && strings.Contains(string(body), "production")) {
			t.Fatalf("%s: the preview names a hidden host: %s", name, body)
		}
		if name == "include" && (len(set.UnknownIncludes) != 1 || set.UnknownIncludes[0] != "production-1") {
			t.Fatalf("a hidden host named in include is an unknown one, got %v", set.UnknownIncludes)
		}
		// The hash of the preview is accepted by the run that follows.
		if _, err = s.SubmitOperationForRule(ctx, token, rule, set.TargetsHash, run("uptime")); err != nil {
			t.Fatalf("%s: run with the previewed hash = %v", name, err)
		}
	}
	// A member with environment roles still gets the refusal that names the environment.
	_, err = s.SubmitOperationForRule(ctx, f.member, domain.TargetRule{All: true}, "", run("uptime"))
	wantMissing(t, "member rule over every environment", err, "default", "production")
}

// A replay goes through the visibility and redaction of GetOperation.
func TestIdempotentReplayFollowsRunVisibility(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	request := SubmitRequest{HostIDs: []resource.ID{f.productionHost}, TaskRequest: run("echo", "secret")}
	submit := func(p domain.Principal, hosts []resource.ID) func(context.Context) (*resource.Operation, error) {
		return func(ctx context.Context) (*resource.Operation, error) {
			return s.SubmitOperation(ctx, p, hosts, request.TaskRequest)
		}
	}
	first, err := s.SubmitIdempotent(ctx, f.owner, "vis-1", request, submit(f.owner, request.HostIDs))
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.SubmitIdempotent(ctx, f.owner, "vis-1", request, submit(f.owner, request.HostIDs))
	if err != nil || again.ID != first.ID {
		t.Fatalf("a normal replay = %v, %v; want the same run", again, err)
	}
	// The same user, now as a token limited to staging, cannot see the run.
	limited := f.owner
	limited.APITokenID = 9
	limited.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	created := false
	_, err = s.SubmitIdempotent(ctx, limited, "vis-1", request, func(context.Context) (*resource.Operation, error) {
		created = true
		return nil, errors.New("must not submit")
	})
	if !errors.Is(err, resource.ErrOperationNotFound) || created {
		t.Fatalf("replay by a token that cannot see the run = %v (submitted %v), want not found", err, created)
	}
	// A reader token in production sees the run without arguments or output.
	reader := limited
	reader.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator, f.production.ID: domain.RoleReader}
	shown, err := s.SubmitIdempotent(ctx, reader, "vis-1", request, func(context.Context) (*resource.Operation, error) {
		return nil, errors.New("must not submit")
	})
	if err != nil || shown.ID != first.ID {
		t.Fatalf("replay by a reader = %v, %v", shown, err)
	}
	if strings.Contains(string(shown.Spec.Task.Input), "secret") {
		t.Fatalf("a reader's replay shows the arguments: %s", shown.Spec.Task.Input)
	}
	// The reason of a run goes the same way as its arguments.
	why := request
	why.Reason = "secret reason"
	if _, err := s.SubmitIdempotent(ctx, f.owner, "vis-2", why, func(ctx context.Context) (*resource.Operation, error) {
		return s.SubmitOperation(ctx, f.owner, why.HostIDs, why.TaskRequest)
	}); err != nil {
		t.Fatal(err)
	}
	shown, err = s.SubmitIdempotent(ctx, reader, "vis-2", why, func(context.Context) (*resource.Operation, error) {
		return nil, errors.New("must not submit")
	})
	if err != nil || shown.Spec.Reason != "" {
		t.Fatalf("a limited reader token sees the reason %q, %v", shown.Spec.Reason, err)
	}
}

// retryOf must not tell a limited token anything about a run it cannot see: a
// hidden run is refused with the same words as one that does not exist.
func TestScopedTokenCannotRetryHiddenRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	hidden, err := s.SubmitOperation(ctx, f.owner, []resource.ID{f.productionHost}, run("echo", "secret"))
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	token := f.operator
	token.APITokenID = 9
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	retry := func(id resource.ID, args ...string) string {
		t.Helper()
		request := run(args...)
		request.RetryOf = id
		_, err := s.SubmitOperation(ctx, token, []resource.ID{f.stagingHost}, request)
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("retry of %s = %v", id, err)
		}
		return err.Error()
	}
	want := retry(unknown, "echo", "secret")
	check := func(state string) {
		t.Helper()
		for _, word := range []string{"secret", "guess"} {
			if got := retry(hidden.ID, "echo", word); got != want {
				t.Errorf("%s hidden run, %q = %q, want %q", state, word, got, want)
			}
		}
	}
	check("unfinished")
	finishOperation(t, f.managedFixture, hidden)
	check("finished")
}

// retryOf must not confirm a guess of arguments the caller may not see: a right
// and a wrong one are refused with the same words, also for a host that failed
// in the old run and could be retried.
func TestRetryDoesNotConfirmHiddenArguments(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	token := f.operator
	token.APITokenID = 9
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator, f.production.ID: domain.RoleReader}

	retry := func(principal domain.Principal, id resource.ID, word string) error {
		request := run("echo", word)
		request.RetryOf = id
		_, err := s.SubmitOperation(ctx, principal, []resource.ID{f.stagingHost}, request)
		return err
	}
	for _, old := range []struct {
		name  string
		hosts []resource.ID
	}{
		{"production only", []resource.ID{f.productionHost}},
		{"staging and production", []resource.ID{f.stagingHost, f.productionHost}},
	} {
		hidden, err := s.SubmitOperation(ctx, f.owner, old.hosts, run("echo", "pin-4711"))
		if err != nil {
			t.Fatal(err)
		}
		check := func(state string) {
			t.Helper()
			for who, principal := range map[string]domain.Principal{"member": f.member, "token": token} {
				shown, err := s.GetOperation(ctx, principal, hidden.ID)
				if err != nil || len(shown.Spec.Task.Argv()) != 0 {
					t.Fatalf("%s sees the arguments %q, %v", who, shown.Spec.Task.Argv(), err)
				}
				right, wrong := retry(principal, hidden.ID, "pin-4711"), retry(principal, hidden.ID, "pin-0000")
				if !errors.Is(right, domain.ErrInvalidInput) || !errors.Is(wrong, domain.ErrInvalidInput) || right.Error() != wrong.Error() {
					t.Errorf("%s, %s %s run: right guess = %v, wrong guess = %v", who, state, old.name, right, wrong)
				}
			}
		}
		check("unfinished")
		finishOperation(t, f.managedFixture, hidden, old.hosts...)
		check("finished")
	}

	// Whoever sees the arguments retries as before. A member whose right is only
	// an environment role sees none, not even of their own run.
	own, err := s.SubmitOperation(ctx, f.member, []resource.ID{f.stagingHost}, run("echo", "own"))
	if err != nil {
		t.Fatal(err)
	}
	finishOperation(t, f.managedFixture, own, f.stagingHost)
	for who, principal := range map[string]domain.Principal{"operator": f.operator, "token": token} {
		if err := retry(principal, own.ID, "own"); err != nil {
			t.Errorf("%s retries a visible run = %v", who, err)
		}
	}
	right, wrong := retry(f.member, own.ID, "own"), retry(f.member, own.ID, "guess")
	if !errors.Is(right, domain.ErrInvalidInput) || !errors.Is(wrong, domain.ErrInvalidInput) || right.Error() != wrong.Error() {
		t.Errorf("member, own run: right = %v, wrong = %v", right, wrong)
	}
}

// countingOperations counts the reads a run list makes.
type countingOperations struct {
	resource.ApplicationOperationStore
	lists, gets int
}

func (c *countingOperations) ListOperations(ctx context.Context, filter resource.OperationListFilter) ([]resource.OperationSummary, error) {
	c.lists++
	return c.ApplicationOperationStore.ListOperations(ctx, filter)
}

func (c *countingOperations) GetOperation(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.Operation, error) {
	c.gets++
	return c.ApplicationOperationStore.GetOperation(ctx, workspaceID, id)
}

// The run list of a limited token costs the same however many runs other
// environments have: one list query and no run opened.
func TestScopedTokenRunListDoesNotReadHiddenRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	token := f.operator
	token.APITokenID = 9
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleReader}

	submit := func(hosts ...resource.ID) resource.ID {
		t.Helper()
		op, err := s.SubmitOperation(ctx, f.owner, hosts, run("uptime"))
		if err != nil {
			t.Fatal(err)
		}
		return op.ID
	}
	var want []resource.ID // newest first
	for range 3 {
		want = append([]resource.ID{submit(f.stagingHost)}, want...)
		for range 5 {
			submit(f.productionHost)
		}
		submit(f.stagingHost, f.productionHost)
	}

	counting := &countingOperations{ApplicationOperationStore: s.OperationService.operations}
	s.OperationService.operations = counting
	list := func(filter resource.OperationListFilter) *resource.Page[resource.OperationSummary] {
		t.Helper()
		counting.lists, counting.gets = 0, 0
		page, err := s.ListOperations(ctx, token, filter)
		if err != nil {
			t.Fatal(err)
		}
		if counting.lists != 1 || counting.gets != 0 {
			t.Fatalf("a page of %d took %d list queries and opened %d runs, want 1 and 0", len(page.Items), counting.lists, counting.gets)
		}
		return page
	}

	// Pages of one show every visible run once, in order.
	var got []resource.ID
	filter := resource.OperationListFilter{Limit: 1}
	for {
		page := list(filter)
		for _, item := range page.Items {
			got = append(got, item.ID)
		}
		if page.NextCursor == "" {
			break
		}
		if len(got) > len(want) {
			t.Fatalf("pages repeat runs: %v, want %v", got, want)
		}
		filter.After = page.NextCursor
	}
	if !slices.Equal(got, want) {
		t.Fatalf("paged runs = %v, want %v", got, want)
	}
	// Asking for the hidden Host by ID shows nothing, not even the mixed runs.
	if page := list(resource.OperationListFilter{HostID: f.productionHost}); len(page.Items) != 0 {
		t.Fatalf("runs of a hidden host = %+v, want none", page.Items)
	}
	// The environments come from the token, never from the caller's filter.
	if page := list(resource.OperationListFilter{Environments: []int{f.production.ID}}); len(page.Items) != len(want) {
		t.Fatalf("list with a foreign filter = %+v, want the staging runs", page.Items)
	}
	// An empty allow-list sees nothing.
	token.TokenEnvironments = map[int]domain.Role{}
	if page := list(resource.OperationListFilter{}); len(page.Items) != 0 {
		t.Fatalf("empty allow-list = %+v, want none", page.Items)
	}
}
