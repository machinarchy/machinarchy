package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// The environment matrix: one row per use case that changes something or reads
// Hosts, runs or saved work, four callers, and an object in staging, one in
// production and one in both (ADR-111, ADR-112). A new use case that forgets
// the environment check fails here; internal/bootstrap/environment_matrix_test.go
// fails a route that has no row (or written reason) of its own, and names the
// rows below by their `name`.

type envScope int

const (
	inStaging envScope = iota
	inProduction
	inBoth
)

func (s envScope) String() string { return [...]string{"staging", "production", "both"}[s] }

type envOutcome int

const (
	outcomeOK        envOutcome = iota // the call works
	outcomeNamed                       // refused, and the refusal names production (and only it)
	outcomeDenied                      // refused: no right in the workspace role
	outcomeNotFound                    // answers as if the object did not exist
	outcomeNothing                     // no error needs to be found, but nothing of production shows
	outcomeNotTested                   // the route is closed to this caller; the bootstrap test proves it
)

const (
	callerMember   = "member"   // workspace reader, operator in staging only
	callerToken    = "token"    // workspace operator token limited to staging
	callerOperator = "operator" // workspace operator
	callerOwner    = "owner"
)

var envCallers = []string{callerMember, callerToken, callerOperator, callerOwner}

type envRow struct {
	name   string
	scopes []envScope
	// act makes the object in the scope (as someone else, where the call needs a
	// stored object) and calls the use case as who. The text is what the caller
	// got back, for the leak check.
	act    func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (text string, err error)
	want   func(caller string, scope envScope) envOutcome
	benign []error // errors that still mean "the check let the call through"
}

// changes is the rule for a call that needs a right where the work acts: the
// workspace roles always, a member only in staging, no limited token (the route
// is closed to it).
func changes(caller string, scope envScope) envOutcome {
	switch {
	case caller == callerToken:
		return outcomeNotTested
	case caller == callerMember && scope != inStaging:
		return outcomeNamed
	}
	return outcomeOK
}

// reads is the rule for a call that only reads: the workspace role covers every
// environment; a limited token sees staging, and the rest does not exist for it.
func reads(caller string, scope envScope) envOutcome {
	if caller == callerToken && scope != inStaging {
		return outcomeNotFound
	}
	return outcomeOK
}

// seesNothingOfProduction is the rule for a call that takes a rule or a list:
// no error is needed, but nothing of production shows to a limited token.
func seesNothingOfProduction(caller string, scope envScope) envOutcome {
	if caller == callerToken && scope != inStaging {
		return outcomeNothing
	}
	return outcomeOK
}

// somewhere is the rule for work that needs the right in one environment at
// least, and touches no server (ADR-131 §2). No limited token gets it.
func somewhere(caller string, _ envScope) envOutcome {
	if caller == callerToken {
		return outcomeNotTested
	}
	return outcomeOK
}

// outputs is the rule for output and exports, which can carry secrets (AUDIT
// S-04): who may run commands in every environment of the hosts reads them.
func outputs(caller string, scope envScope) envOutcome {
	switch {
	case caller == callerMember && scope != inStaging:
		return outcomeNamed
	case caller == callerToken && scope != inStaging:
		return outcomeNotFound
	}
	return outcomeOK
}

// shownHere is the rule for an answer that only leaves its details out.
func shownHere(caller string, scope envScope) envOutcome {
	switch {
	case caller == callerToken:
		return outcomeNotTested
	case caller == callerMember && scope != inStaging:
		return outcomeDenied
	}
	return outcomeOK
}

func (f *envFixture) hostsIn(scope envScope) []resource.ID {
	switch scope {
	case inStaging:
		return []resource.ID{f.stagingHost}
	case inProduction:
		return []resource.ID{f.productionHost}
	case inBoth:
	}
	return []resource.ID{f.stagingHost, f.productionHost}
}

func (f *envFixture) ruleIn(scope envScope) domain.TargetRule {
	switch scope {
	case inStaging:
		return domain.TargetRule{Selector: "environment=staging"}
	case inProduction:
		return domain.TargetRule{Selector: "environment=production"}
	case inBoth:
	}
	return domain.TargetRule{Selector: "environment in (staging,production)"}
}

func (f *envFixture) hostIn(scope envScope) resource.ID {
	return f.hostsIn(scope)[len(f.hostsIn(scope))-1]
}

func (f *envFixture) environmentIn(scope envScope) int {
	if scope == inStaging {
		return f.staging.ID
	}
	return f.production.ID
}

var (
	allScopes  = []envScope{inStaging, inProduction, inBoth}
	hostScopes = []envScope{inStaging, inProduction}
)

// importIn is a file with a host in each environment of the scope.
func importIn(scope envScope) importfile.File {
	text := "name: x\nhosts:\n"
	if scope != inProduction {
		text += "  - {name: imported-a, address: 192.0.2.61, env: staging, access: none}\n"
	}
	if scope != inStaging {
		text += "  - {name: imported-b, address: 192.0.2.62, env: production, access: none}\n"
	}
	return importfile.File{Name: "x.yaml", Text: text}
}

// importChanges is changes for an import, which is open to a limited token.
func importChanges(caller string, scope envScope) envOutcome {
	if caller == callerToken {
		return reads(caller, scope)
	}
	return changes(caller, scope)
}

// importRefusal turns the one mistake of an import into the error that another
// call would give.
func importRefusal(err error) error {
	var refused *ImportRefusedError
	if errors.As(err, &refused) && len(refused.Mistakes) == 1 {
		switch message := refused.Mistakes[0].Message; {
		case strings.Contains(message, "anything in production"):
			return &domain.EnvironmentRoleError{Names: []string{"production"}}
		case strings.HasPrefix(message, `there is no environment "production"`):
			return resource.ErrHostNotFound
		}
	}
	return err
}

func newHostSpec() resource.HostSpec {
	return resource.HostSpec{Presence: resource.PresenceManaged, AccessTarget: resource.HostAccessTarget{Endpoint: "192.0.2.20:22"}}
}

func asJSON(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func (f *envFixture) startRun(t *testing.T, scope envScope) *resource.Operation {
	t.Helper()
	op, err := f.service.SubmitOperation(context.Background(), f.owner, f.hostsIn(scope), run("sleep", "60"))
	if err != nil {
		t.Fatal(err)
	}
	return op
}

func (f *envFixture) saveSchedule(t *testing.T, scope envScope) *resource.Schedule {
	t.Helper()
	schedule, err := f.service.CreateSchedule(context.Background(), f.operator, "saved", scheduleSpec([]string{"echo", "hi"}, f.hostsIn(scope)...), "")
	if err != nil {
		t.Fatal(err)
	}
	return schedule
}

func (f *envFixture) saveAssignment(t *testing.T, scope envScope) *resource.ConfigAssignment {
	t.Helper()
	configuration, err := f.service.CreateConfiguration(context.Background(), f.operator, "motd", fileDocument("motd"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(configuration.ID, 1, 5)
	spec.Targets = f.ruleIn(scope)
	assignment, err := f.service.CreateConfigAssignment(context.Background(), f.operator, "saved-motd", spec, "")
	if err != nil {
		t.Fatal(err)
	}
	return assignment
}

func (f *envFixture) makeWorkflow(t *testing.T) {
	t.Helper()
	setDependency(t, f.service, "identities", f.stores.Access)
	if _, err := f.service.GetWorkflow(context.Background(), f.owner, "maintain"); err != nil {
		if _, err = f.service.CreateWorkflow(context.Background(), f.operator, "maintain", []byte(twoSteps)); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *envFixture) startWorkflow(t *testing.T, scope envScope) *resource.WorkflowRun {
	t.Helper()
	ctx := context.Background()
	f.makeWorkflow(t)
	started, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", resource.WorkflowRunSettings{HostIDs: f.hostsIn(scope), BatchSize: 1, FailureThreshold: 1})
	if err != nil {
		t.Fatal(err)
	}
	return started
}

func hostRevision(t *testing.T, f *envFixture, id resource.ID) (uint64, uint64, resource.HostSpec) {
	t.Helper()
	host, err := f.service.GetHost(context.Background(), f.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	return host.Metadata.Revision, host.Metadata.Generation, host.Spec
}

func envRows() []envRow {
	ctx := context.Background()
	return []envRow{
		// Hosts
		{name: "host.get", scopes: hostScopes, want: reads,
			act: func(_ *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				host, err := f.service.GetHostDetail(ctx, who, f.hostIn(scope))
				return asJSON(host), err
			}},
		{name: "host.list", scopes: []envScope{inBoth}, want: seesNothingOfProduction,
			act: func(_ *testing.T, f *envFixture, who domain.Principal, _ envScope) (string, error) {
				page, err := f.service.ListHosts(ctx, who, HostQuery{})
				return asJSON(page), err
			}},
		{name: "host.create", scopes: hostScopes, want: changes,
			act: func(_ *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				spec := newHostSpec()
				host, err := f.service.CreateHostInEnvironment(ctx, who, f.environmentIn(scope), "new-host", nil, spec)
				return asJSON(host), err
			}},
		{name: "host.batch", scopes: hostScopes, want: changes,
			act: func(_ *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				spec := newHostSpec()
				result, err := f.service.CreateHostsBatch(ctx, who, []HostCreate{{Name: "batch-host", EnvironmentID: f.environmentIn(scope), Spec: spec}}, false)
				if err == nil && result.Results[0].Status == BatchForbidden {
					err = fmt.Errorf("%w: %s", domain.ErrPermissionDenied, result.Results[0].Error)
				}
				return asJSON(result), err
			}},
		// An import says all that is wrong at once, so its refusal is a list.
		{name: "import.list", scopes: []envScope{inStaging, inProduction, inBoth}, want: importChanges,
			act: func(_ *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				result, err := f.service.Import(ctx, who, ImportRequest{File: importIn(scope), ValidateOnly: true})
				return asJSON(result), importRefusal(err)
			}},
		{name: "import.read", scopes: []envScope{inStaging, inProduction, inBoth}, want: reads,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				mustImport(t, f.managedFixture, f.owner, ImportRequest{File: importIn(scope)})
				page, err := f.service.ListImports(ctx, who, "", 0)
				if err != nil {
					return "", err
				}
				_, numbersErr := f.service.ListImportNumbers(ctx, who, "x", 0, 0)
				detail, err := f.service.GetImport(ctx, who, "x")
				if !errors.Is(numbersErr, err) {
					t.Errorf("its numbers = %v, itself = %v", numbersErr, err)
				}
				return asJSON(page) + asJSON(detail), err
			}},
		// The file holds programs, so a member sees it only when all of it stands
		// where that member may run commands.
		{name: "import.file", scopes: []envScope{inStaging, inProduction, inBoth}, want: func(caller string, scope envScope) envOutcome {
			if caller == callerMember && scope != inStaging {
				return outcomeDenied
			}
			return reads(caller, scope)
		},
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				mustImport(t, f.managedFixture, f.owner, ImportRequest{File: importIn(scope)})
				number, err := f.service.GetImportNumber(ctx, who, "x", 1)
				if err == nil && number.TextHidden {
					err = domain.ErrPermissionDenied
				}
				return asJSON(number), err
			}},
		{name: "import.remove", scopes: []envScope{inStaging, inProduction, inBoth}, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				mustImport(t, f.managedFixture, f.owner, ImportRequest{File: importIn(scope)})
				result, err := f.service.Remove(ctx, who, "x", ImportRemovalRequest{ValidateOnly: true})
				return asJSON(result), err
			}},
		{name: "import.rollback", scopes: []envScope{inStaging, inProduction, inBoth}, want: func(caller string, scope envScope) envOutcome {
			switch {
			case caller == callerToken:
				return outcomeNotTested
			case caller == callerMember && scope != inStaging:
				return outcomeDenied // the old file is not for this member either
			}
			return outcomeOK
		},
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				mustImport(t, f.managedFixture, f.owner, ImportRequest{File: importIn(scope)})
				result, err := f.service.Rollback(ctx, who, "x", 1, ImportRequest{ValidateOnly: true})
				return asJSON(result), err
			}},
		{name: "host.update", scopes: hostScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				revision, generation, spec := hostRevision(t, f, f.hostIn(scope))
				return "", f.service.UpdateHost(ctx, who, f.hostIn(scope), revision, generation, spec)
			}},
		{name: "host.move", scopes: hostScopes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				revision, generation, spec := hostRevision(t, f, f.hostIn(scope))
				target := f.staging.ID
				if scope == inStaging {
					target = f.production.ID // moving out of staging needs the target too
				}
				return "", f.service.UpdateHostInEnvironment(ctx, who, f.hostIn(scope), revision, generation, target, spec)
			},
			want: func(caller string, scope envScope) envOutcome {
				if caller == callerMember {
					return outcomeNamed // both ends need the role, one end is always production
				}
				return changes(caller, scope)
			}},
		{name: "host.labels", scopes: hostScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				revision, _, _ := hostRevision(t, f, f.hostIn(scope))
				host, err := f.service.SetHostLabels(ctx, who, f.hostIn(scope), revision, map[string]string{"a": "b"})
				return asJSON(host), err
			}},
		{name: "host.delete", scopes: hostScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				revision, _, _ := hostRevision(t, f, f.hostIn(scope))
				return "", f.service.DeleteHost(ctx, who, f.hostIn(scope), revision)
			}},
		{name: "host.check", scopes: hostScopes, want: changes, benign: []error{ErrHostCheckUnavailable},
			act: func(_ *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				check, err := f.service.CheckHost(ctx, who, f.hostIn(scope))
				return asJSON(check), err
			}},

		// Runs
		{name: "run.submit", scopes: allScopes, want: func(caller string, scope envScope) envOutcome {
			if caller == callerToken && scope != inStaging {
				return outcomeNotFound
			}
			return changes(caller, scope)
		},
			act: func(_ *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				op, err := f.service.SubmitOperation(ctx, who, f.hostsIn(scope), run("uptime"))
				return asJSON(op), err
			}},
		{name: "run.rule", scopes: allScopes, want: func(caller string, scope envScope) envOutcome {
			if caller == callerToken {
				return seesNothingOfProduction(caller, scope)
			}
			return changes(caller, scope)
		},
			act: func(_ *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				op, err := f.service.SubmitOperationForRule(ctx, who, f.ruleIn(scope), "", run("uptime"))
				return asJSON(op), err
			}},
		{name: "run.preview", scopes: allScopes, want: seesNothingOfProduction,
			act: func(_ *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				set, err := f.service.PreviewTargets(ctx, who, f.ruleIn(scope))
				return asJSON(set), err
			}},
		{name: "run.replay", scopes: allScopes, want: func(caller string, scope envScope) envOutcome {
			if caller == callerMember {
				return outcomeNotTested // a key belongs to one caller; the token case is the point
			}
			return reads(caller, scope)
		},
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				request := SubmitRequest{HostIDs: f.hostsIn(scope), TaskRequest: run("echo", "secret")}
				// The key belongs to the user: the first request comes from the same
				// user without the limits of a token.
				creator := who
				creator.APITokenID, creator.TokenEnvironments = 0, nil
				if _, err := f.service.SubmitIdempotent(ctx, creator, "replay", request, func(ctx context.Context) (*resource.Operation, error) {
					return f.service.SubmitOperation(ctx, creator, request.HostIDs, request.TaskRequest)
				}); err != nil {
					t.Fatal(err)
				}
				op, err := f.service.SubmitIdempotent(ctx, who, "replay", request, func(context.Context) (*resource.Operation, error) {
					return nil, errors.New("a replay must not submit")
				})
				return asJSON(op), err
			}},
		{name: "run.list", scopes: []envScope{inBoth}, want: seesNothingOfProduction,
			act: func(t *testing.T, f *envFixture, who domain.Principal, _ envScope) (string, error) {
				hidden := map[resource.ID]bool{}
				for _, scope := range allScopes {
					op := f.startRun(t, scope)
					if scope != inStaging {
						hidden[op.ID] = true
					}
				}
				page, err := f.service.ListOperations(ctx, who, resource.OperationListFilter{})
				if err != nil {
					return "", err
				}
				for _, item := range page.Items {
					if who.Scoped() && hidden[item.ID] {
						return "", fmt.Errorf("the list shows run %s that touches production", item.ID)
					}
				}
				return asJSON(page), nil
			}},
		{name: "run.get", scopes: allScopes, want: reads,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				op, err := f.service.GetOperation(ctx, who, f.startRun(t, scope).ID)
				return asJSON(op), err
			}},
		{name: "run.output", scopes: allScopes, want: outputs,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				output, err := f.service.TargetOutput(ctx, who, f.startRun(t, scope).ID, f.hostsIn(scope)[0], resource.StreamStdout, 0)
				return asJSON(output), err
			}},
		{name: "run.export", scopes: allScopes, benign: []error{resource.ErrOperationNotFinished},
			want: func(caller string, scope envScope) envOutcome {
				if caller == callerToken {
					return outcomeNotTested
				}
				return outputs(caller, scope)
			},
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				export, err := f.service.ExportOperation(ctx, who, f.startRun(t, scope).ID)
				return asJSON(export), err
			}},
		{name: "run.cancel", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				op, err := f.service.CancelOperation(ctx, who, f.startRun(t, scope).ID)
				return asJSON(op), err
			}},

		// Saved work
		{name: "schedule.create", scopes: allScopes, want: changes,
			act: func(_ *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				schedule, err := f.service.CreateSchedule(ctx, who, "new", scheduleSpec([]string{"echo", "hi"}, f.hostsIn(scope)...), "")
				return asJSON(schedule), err
			}},
		{name: "schedule.update", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				saved := f.saveSchedule(t, scope)
				schedule, err := f.service.UpdateSchedule(ctx, who, saved.ID, saved.Revision, scheduleSpec([]string{"echo", "hi"}, f.stagingHost), "")
				return asJSON(schedule), err
			}},
		{name: "schedule.enable", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				saved := f.saveSchedule(t, scope)
				schedule, err := f.service.EnableSchedule(ctx, who, saved.ID, saved.Revision, nil)
				return asJSON(schedule), err
			}},
		{name: "schedule.disable", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				saved := f.saveSchedule(t, scope)
				schedule, err := f.service.DisableSchedule(ctx, who, saved.ID, saved.Revision)
				return asJSON(schedule), err
			}},
		{name: "schedule.delete", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				saved := f.saveSchedule(t, scope)
				return "", f.service.DeleteSchedule(ctx, who, saved.ID, saved.Revision)
			}},
		{name: "assignment.create", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				configuration, err := f.service.CreateConfiguration(ctx, f.operator, "motd", fileDocument("motd"), nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				spec := detect(configuration.ID, 1, 5)
				spec.Targets = f.ruleIn(scope)
				assignment, err := f.service.CreateConfigAssignment(ctx, who, "new-motd", spec, "")
				return asJSON(assignment), err
			}},
		{name: "assignment.update", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				saved := f.saveAssignment(t, scope)
				spec := saved.ConfigAssignmentSpec
				spec.Targets = f.ruleIn(inStaging)
				assignment, err := f.service.UpdateConfigAssignment(ctx, who, saved.ID, saved.ResourceVersion, spec, "")
				return asJSON(assignment), err
			}},
		{name: "assignment.delete", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				saved := f.saveAssignment(t, scope)
				return "", f.service.DeleteConfigAssignment(ctx, who, saved.ID, saved.ResourceVersion)
			}},
		{name: "workflow.start", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				f.makeWorkflow(t)
				started, err := f.service.StartWorkflowRun(ctx, who, "maintain", resource.WorkflowRunSettings{HostIDs: f.hostsIn(scope), BatchSize: 1, FailureThreshold: 1})
				return asJSON(started), err
			}},
		{name: "workflow.pause", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				started, err := f.service.PauseWorkflowRun(ctx, who, f.startWorkflow(t, scope).ID)
				return asJSON(started), err
			}},
		{name: "workflow.abort", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				started, err := f.service.AbortWorkflowRun(ctx, who, f.startWorkflow(t, scope).ID)
				return asJSON(started), err
			}},
		{name: "workflow.resume", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				paused := f.startWorkflow(t, scope)
				if _, err := f.service.PauseWorkflowRun(ctx, f.operator, paused.ID); err != nil {
					t.Fatal(err)
				}
				resumed, err := f.service.ResumeWorkflowRun(ctx, who, paused.ID)
				return asJSON(resumed), err
			}},
	}
}

// workRows are the calls that a role in one environment covers since ADR-131.
func workRows() []envRow {
	ctx := context.Background()
	once := []envScope{inStaging}
	shown := func(detailed bool) error {
		if detailed {
			return nil
		}
		return domain.ErrPermissionDenied // the answer leaves the details out
	}
	return []envRow{
		{name: "run.arguments", scopes: allScopes, want: shownHere,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				op, err := f.service.GetOperation(ctx, who, f.startRun(t, scope).ID)
				if err != nil {
					return "", err
				}
				return asJSON(op), shown(len(op.Spec.Task.Argv()) != 0)
			}},
		{name: "run.follow", scopes: allScopes, want: shownHere,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				followed, err := f.service.FollowOperation(ctx, who, f.startRun(t, scope).ID)
				if err != nil {
					return "", err
				}
				return asJSON(followed.Operation), shown(followed.ShowsOutput)
			}},
		{name: "run.titles", scopes: allScopes, want: shownHere,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				id := f.startRun(t, scope).ID
				page, err := f.service.ListOperations(ctx, who, resource.OperationListFilter{})
				if err != nil {
					return "", err
				}
				for _, item := range page.Items {
					if item.ID == id {
						return asJSON(item), shown(item.Title != "")
					}
				}
				return "", resource.ErrOperationNotFound
			}},
		{name: "configuration.create", scopes: once, want: somewhere,
			act: func(_ *testing.T, f *envFixture, who domain.Principal, _ envScope) (string, error) {
				configuration, err := f.service.CreateConfiguration(ctx, who, "new", fileDocument("motd"), nil, nil)
				return asJSON(configuration), err
			}},
		{name: "configuration.validate", scopes: once, want: somewhere,
			act: func(_ *testing.T, f *envFixture, who domain.Principal, _ envScope) (string, error) {
				check, err := f.service.ValidateConfiguration(ctx, who, fileDocument("motd"))
				return asJSON(check), err
			}},
		{name: "configuration.publish", scopes: once, want: somewhere,
			act: func(t *testing.T, f *envFixture, who domain.Principal, _ envScope) (string, error) {
				configuration, err := f.service.CreateConfiguration(ctx, f.operator, "motd", fileDocument("motd"), nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				revision, err := f.service.PublishConfigurationRevision(ctx, who, configuration.ID, 1, fileDocument("issue"), nil, nil, false)
				return asJSON(revision), err
			}},
		{name: "plan.create", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				plan, err := f.service.PlanConfigAssignment(ctx, who, f.saveAssignment(t, scope).Name)
				return asJSON(plan), err
			}},
		{name: "plan.read", scopes: allScopes, want: shownHere,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				plan, err := f.service.GetConfigPlan(ctx, who, f.driftedIn(t, scope).ID)
				if err != nil {
					return "", err
				}
				return asJSON(plan), shown(plan.Hash != "")
			}},
		{name: "apply.start", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				plan := f.driftedIn(t, scope)
				applied, err := f.service.ApplyConfigPlan(ctx, who, plan.ID, plan.Hash)
				return asJSON(applied), err
			}},
		{name: "apply.read", scopes: allScopes, want: shownHere,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				plan := f.driftedIn(t, scope)
				applied, err := f.service.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash)
				if err != nil {
					t.Fatal(err)
				}
				done := map[resource.ID]bool{}
				for _, host := range applied.Hosts {
					if done[host.OperationID] {
						continue
					}
					done[host.OperationID] = true
					finishObserve(t, f.managedFixture, host.OperationID, answerWith(configv1.ItemResult{ID: "motd", Type: configv1.TypeFile,
						Status: configv1.StatusChanged, HostMayHaveChanged: true, Changes: drifted("motd").Changes}))
				}
				read, err := f.service.GetConfigApply(ctx, who, plan.ID)
				if err != nil {
					return "", err
				}
				return asJSON(read), shown(len(read.Hosts[0].Items[0].Changes) != 0)
			}},
		{name: "assignment.promote", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				target := f.saveAssignment(t, scope)
				if _, err := f.service.PublishConfigurationRevision(ctx, f.operator, target.ConfigurationID, 1, fileDocument("issue"), nil, nil, false); err != nil {
					t.Fatal(err)
				}
				spec := detect(target.ConfigurationID, 2, 5)
				spec.Targets = f.ruleIn(inStaging)
				source, err := f.service.CreateConfigAssignment(ctx, f.operator, "source", spec, "")
				if err != nil {
					t.Fatal(err)
				}
				moved, err := f.service.PromoteConfigAssignment(ctx, who, target.ID, source.Name, ConfigMoveRequest{ExpectedResourceVersion: target.ResourceVersion})
				if err == nil {
					err = moved.PlanError
				}
				return asJSON(moved), err
			}},
		{name: "assignment.rollback", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				saved := f.saveAssignment(t, scope)
				if _, err := f.service.PublishConfigurationRevision(ctx, f.operator, saved.ConfigurationID, 1, fileDocument("issue"), nil, nil, false); err != nil {
					t.Fatal(err)
				}
				spec := saved.ConfigAssignmentSpec
				spec.Revision = 2
				newer, err := f.service.UpdateConfigAssignment(ctx, f.operator, saved.ID, saved.ResourceVersion, spec, "")
				if err != nil {
					t.Fatal(err)
				}
				moved, err := f.service.RollbackConfigAssignment(ctx, who, newer.ID, 1, "", ConfigMoveRequest{ExpectedResourceVersion: newer.ResourceVersion})
				if err == nil {
					err = moved.PlanError
				}
				return asJSON(moved), err
			}},
		{name: "pause.create", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				pause, err := f.service.PauseConfigEnforcement(ctx, who, f.saveAssignment(t, scope).Name, resource.PauseSuppression, "",
					time.Time{}, time.Now().Add(time.Hour), "maintenance")
				return asJSON(pause), err
			}},
		{name: "pause.end", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				saved := f.saveAssignment(t, scope)
				pause, err := f.service.PauseConfigEnforcement(ctx, f.operator, saved.Name, resource.PauseSuppression, "",
					time.Time{}, time.Now().Add(time.Hour), "maintenance")
				if err != nil {
					t.Fatal(err)
				}
				return "", f.service.ResumeConfigEnforcement(ctx, who, saved.Name, string(pause.ID))
			}},
		{name: "rollout.start", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				plan := f.driftedIn(t, scope)
				started, err := f.service.StartConfigRollout(ctx, who, plan.ID, plan.Hash, resource.ConfigRolloutSettings{BatchSize: 1, FailureThreshold: 1})
				return asJSON(started), err
			}},
		{name: "rollout.pause", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				rollout, err := f.service.PauseConfigRollout(ctx, who, f.rolloutIn(t, scope))
				return asJSON(rollout), err
			}},
		{name: "rollout.abort", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				rollout, err := f.service.AbortConfigRollout(ctx, who, f.rolloutIn(t, scope))
				return asJSON(rollout), err
			}},
		{name: "rollout.resume", scopes: allScopes, want: changes,
			act: func(t *testing.T, f *envFixture, who domain.Principal, scope envScope) (string, error) {
				id := f.rolloutIn(t, scope)
				if _, err := f.service.PauseConfigRollout(ctx, f.operator, id); err != nil {
					t.Fatal(err)
				}
				rollout, err := f.service.ResumeConfigRollout(ctx, who, id)
				return asJSON(rollout), err
			}},
		{name: "template.read", scopes: once, want: somewhere,
			act: func(t *testing.T, f *envFixture, who domain.Principal, _ envScope) (string, error) {
				if _, err := f.service.CreateRunTemplate(ctx, f.operator, "restart", resource.RunTemplateSpec{Program: "uptime"}); err != nil {
					t.Fatal(err)
				}
				revision, err := f.service.GetRunTemplateRevision(ctx, who, "restart", 1)
				return asJSON(revision), err
			}},
		{name: "workflow.read", scopes: once, want: somewhere,
			act: func(t *testing.T, f *envFixture, who domain.Principal, _ envScope) (string, error) {
				f.makeWorkflow(t)
				version, err := f.service.GetWorkflowVersion(ctx, who, "maintain", 1)
				if err != nil {
					return "", err
				}
				return asJSON(version), shown(strings.Contains(asJSON(version), "echo"))
			}},
	}
}

// driftedIn is a complete plan, with a change on every host, of an assignment
// in the scope.
func (f *envFixture) driftedIn(t *testing.T, scope envScope) *ConfigPlanView {
	t.Helper()
	setDependency(t, f.service, "identities", f.stores.Access)
	f.saveAssignment(t, scope)
	return observedPlan(t, f.managedFixture, "saved-motd", func(resource.ID) []configv1.ItemResult {
		return []configv1.ItemResult{drifted("motd")}
	})
}

// rolloutIn starts a rollout in the scope as a workspace operator.
func (f *envFixture) rolloutIn(t *testing.T, scope envScope) resource.ID {
	t.Helper()
	plan := f.driftedIn(t, scope)
	started, err := f.service.StartConfigRollout(context.Background(), f.operator, plan.ID, plan.Hash,
		resource.ConfigRolloutSettings{BatchSize: 1, FailureThreshold: 1})
	if err != nil {
		t.Fatal(err)
	}
	return started.RolloutID
}

func classify(err error, benign []error) envOutcome {
	var denied *domain.EnvironmentRoleError
	switch {
	case err == nil:
		return outcomeOK
	case errors.As(err, &denied) && len(denied.Names) == 1 && denied.Names[0] == "production":
		return outcomeNamed
	case strings.Contains(err.Error(), "permission denied in environment: production") && !strings.Contains(err.Error(), "staging"):
		return outcomeNamed // a batch result carries its refusal as text
	case errors.Is(err, domain.ErrPermissionDenied):
		return outcomeDenied
	case errors.Is(err, resource.ErrHostNotFound), errors.Is(err, resource.ErrOperationNotFound), errors.Is(err, resource.ErrImportNotFound):
		return outcomeNotFound
	}
	for _, ok := range benign {
		if errors.Is(err, ok) {
			return outcomeOK
		}
	}
	return -1
}

func (o envOutcome) String() string {
	names := [...]string{"allowed", "refused naming production", "permission denied", "not found", "nothing of production", "not tested"}
	if o < 0 || int(o) >= len(names) {
		return "another error"
	}
	return names[o]
}

func TestEnvironmentRolesMatrix(t *testing.T) {
	t.Parallel()
	names := map[string]bool{}
	for _, row := range append(envRows(), workRows()...) {
		if names[row.name] {
			t.Fatalf("row %s is listed twice", row.name)
		}
		names[row.name] = true
		for _, scope := range row.scopes {
			for _, caller := range envCallers {
				want := row.want(caller, scope)
				if want == outcomeNotTested {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s/%s", row.name, scope, caller), func(t *testing.T) {
					f := newEnvFixture(t)
					// Distinct addresses, so a leak of the address is seen.
					revision, generation, spec := hostRevision(t, f, f.productionHost)
					spec.AccessTarget.Endpoint = "203.0.113.99:22"
					if err := f.service.UpdateHost(context.Background(), f.owner, f.productionHost, revision, generation, spec); err != nil {
						t.Fatal(err)
					}
					who := map[string]domain.Principal{callerMember: f.member, callerOperator: f.operator, callerOwner: f.owner}[caller]
					if caller == callerToken {
						who = f.operator
						who.APITokenID = 9
						who.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator}
					}
					text, err := row.act(t, f, who, scope)
					got := classify(err, row.benign)
					if want == outcomeNothing {
						if err != nil {
							got = outcomeNothing // an error that names nothing is as good as an empty answer
						} else if got == outcomeOK {
							got = outcomeNothing
						}
					}
					if got != want {
						t.Fatalf("%s as %s on %s = %v (%v), want %v", row.name, caller, scope, got, err, want)
					}
					if caller == callerToken {
						answer := text
						if err != nil {
							answer += err.Error()
						}
						for _, secret := range []string{"production", string(f.productionHost), "203.0.113.99"} {
							if strings.Contains(answer, secret) {
								t.Fatalf("the answer to the token names %q: %s", secret, answer)
							}
						}
					}
				})
			}
		}
	}
}
