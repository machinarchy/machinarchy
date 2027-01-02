package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// confirmations are the audit events of approvalPlaces, by how somebody let the
// change go on.
var (
	confirmations = []string{domain.AuditOperationConfirmed, domain.AuditConfigAssignmentRolloutConfirmed,
		domain.AuditWorkflowRunConfirmed, domain.AuditConfigAssignmentEnforcementConfirmed}
	approvals = []string{domain.AuditOperationApproved, domain.AuditConfigAssignmentRolloutApproved,
		domain.AuditWorkflowRunApproved, domain.AuditConfigAssignmentEnforcementApproved}
)

func auditedAny(t *testing.T, f *managedFixture, actions []string) []domain.AuditEvent {
	t.Helper()
	var events []domain.AuditEvent
	for _, action := range actions {
		events = append(events, auditActions(t, f, action)...)
	}
	return events
}

// alone makes f.owner the only owner, for as long as the wait asks.
func (p *people) alone() {
	p.t.Helper()
	p.exec(`UPDATE workspace_memberships SET role = 'operator' WHERE user_id <> ?`, p.owner.UserID)
	p.exec(`UPDATE workspaces SET owner_lost_at = NULL`)
}

// The only owner confirms a held change in every place that decides one: their
// own, and that of an account they have just set up (ADR-123 §6).
func TestTheOnlyOwnerConfirms(t *testing.T) {
	t.Parallel()
	requesters := map[string]struct {
		who  func(p *people) domain.Principal
		note string
	}{
		"own change":    {func(p *people) domain.Principal { return p.owner }, "confirmed by the only owner, who also asked for it"},
		"a new account": {func(p *people) domain.Principal { return p.add(p.owner, "ben") }, " set up ben on "},
		"own API token": {func(p *people) domain.Principal {
			return storedToken(p.t, &envFixture{managedFixture: p.managedFixture}, p.owner, "own", "")
		}, "who also asked for it"},
	}
	for place, hold := range approvalPlaces {
		for name, tc := range requesters {
			if name == "own API token" && place != "run" {
				continue // the places differ in what a token may start, not in who decides
			}
			t.Run(place+"/"+name, func(t *testing.T) {
				t.Parallel()
				onEngines(t, func(t *testing.T, f *managedFixture) {
					p := newPeople(t, f)
					requester := tc.who(p)
					p.alone()
					f.operator = requester
					// Stages before the one that waits are decided here.
					codes := &freshFake{}
					setDependency(t, f.service, "fresh", codes)
					held := hold(t, f)
					before, codesBefore := len(auditedAny(t, f, confirmations)), len(codes.uses)
					approvedBefore := len(auditedAny(t, f, approvals))

					for why, refusal := range map[string]error{"no code": domain.ErrFreshCodeRequired, "a wrong code": domain.ErrWrongCode,
						"no second factor": domain.ErrFreshCodeNeedsFactor} {
						codes.err = refusal
						if err := held.approve(f.owner); !errors.Is(err, refusal) {
							t.Fatalf("%s: %v, want %v", why, err, refusal)
						}
					}
					codes.err = nil
					asked := len(codes.uses)
					if err := held.approve(tokenOf(f.owner)); err == nil {
						t.Fatal("an API token confirmed it")
					}
					if len(codes.uses) != asked {
						t.Fatal("an API token got as far as the code")
					}
					if got := len(auditedAny(t, f, confirmations)); got != before {
						t.Fatalf("%d refused confirmations are recorded", got-before)
					}

					if err := held.approve(f.owner); err != nil {
						t.Fatalf("with a code = %v", err)
					}
					if len(codes.uses) != asked+1 || codes.uses[asked] != domain.SecondFactorForConfirm {
						t.Errorf("codes used = %v after %d", codes.uses[codesBefore:], asked)
					}
					events := auditedAny(t, f, confirmations)
					if len(events) != before+1 || len(auditedAny(t, f, approvals)) != approvedBefore {
						t.Fatalf("%d confirmations and %d approvals are recorded, want one more confirmation", len(events)-before, len(auditedAny(t, f, approvals))-approvedBefore)
					}
					found := false
					for _, event := range events {
						found = found || strings.HasPrefix(event.Details["note"], "confirmed by the only owner") && strings.Contains(event.Details["note"], tc.note)
					}
					if !found {
						t.Errorf("no note with %q in %+v", tc.note, events)
					}
					// Enforcement can be approved again at any time, with another code.
					if err := held.approve(f.owner); err == nil && place != "enforcement" {
						t.Error("it was confirmed twice")
					}
				})
			})
		}
	}
}

// Who else could decide, or could until lately, is not passed by.
func TestTheOnlyOwnerCannotPassByAnotherOwner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for place, hold := range approvalPlaces {
		t.Run(place, func(t *testing.T) {
			t.Parallel()
			onEngines(t, func(t *testing.T, f *managedFixture) {
				p := newPeople(t, f)
				p.alone()
				f.operator = f.owner
				codes := &freshFake{}
				setDependency(t, f.service, "fresh", codes)
				held := hold(t, f)
				used := len(codes.uses)
				refused := func(step string, want error) {
					t.Helper()
					err := held.approve(f.owner)
					if errors.Is(err, resource.ErrEnforceSelfApproval) {
						err = resource.ErrSelfApproval // the same refusal, in the words of enforcement
					}
					if !errors.Is(err, want) {
						t.Fatalf("%s: %v, want %v", step, err, want)
					}
				}
				anna := p.old("anna")
				refused("beside another owner", resource.ErrSelfApproval)

				// Taking the role away, or the member, does not help for 7 days.
				p.raise(f.owner, anna, domain.RoleOperator)
				refused("after a demotion", domain.ErrOnlyOwnerWait)
				p.exec(`UPDATE workspaces SET owner_lost_at = NULL`)
				p.raise(f.owner, anna, domain.RoleOwner)
				if err := f.stores.Users.RemoveWorkspaceMember(ctx, anna.WorkspaceID, anna.UserID); err != nil {
					t.Fatal(err)
				}
				refused("after a removal", domain.ErrOnlyOwnerWait)
				p.exec(`UPDATE workspaces SET owner_lost_at = ?`, stored(time.Now().Add(-domain.OnlyOwnerWait+time.Minute)))
				refused("a minute too early", domain.ErrOnlyOwnerWait)
				if len(codes.uses) != used {
					t.Fatalf("refusals used up %d codes", len(codes.uses)-used)
				}
				// Losing somebody who was no owner starts no wait.
				p.exec(`UPDATE workspaces SET owner_lost_at = ?`, stored(time.Now().Add(-domain.OnlyOwnerWait-time.Minute)))
				ben := p.add(f.owner, "ben")
				if err := f.stores.Users.RemoveWorkspaceMember(ctx, ben.WorkspaceID, ben.UserID); err != nil {
					t.Fatal(err)
				}
				if err := held.approve(f.owner); err != nil {
					t.Fatalf("after 7 days = %v", err)
				}
			})
		})
	}
}

// Who else could decide is judged where the confirmation is stored: an owner who
// comes, or goes, while the code is checked is not passed by either.
func TestTheOnlyOwnerIsCountedWhenItIsStored(t *testing.T) {
	t.Parallel()
	for place, hold := range approvalPlaces {
		for name, meanwhile := range map[string]func(p *people, anna domain.Principal){
			"another owner comes": func(p *people, anna domain.Principal) { p.raise(p.owner, anna, domain.RoleOwner) },
			"an owner goes": func(p *people, anna domain.Principal) {
				p.raise(p.owner, anna, domain.RoleOwner)
				p.raise(p.owner, anna, domain.RoleOperator)
			},
		} {
			t.Run(place+"/"+name, func(t *testing.T) {
				t.Parallel()
				onEngines(t, func(t *testing.T, f *managedFixture) {
					p := newPeople(t, f)
					anna := p.old("anna")
					p.alone()
					f.operator = f.owner
					codes := &freshFake{}
					setDependency(t, f.service, "fresh", codes)
					held := hold(t, f)
					before := len(auditedAny(t, f, confirmations))
					codes.meanwhile = func() {
						codes.meanwhile = nil
						meanwhile(p, anna)
					}
					if err := held.approve(f.owner); err == nil {
						t.Error("it was confirmed")
					}
					if codes.meanwhile != nil {
						t.Fatal("it was refused before the code was checked")
					}
					if got := len(auditedAny(t, f, confirmations)) - before; got != 0 {
						t.Errorf("%d confirmations are recorded", got)
					}
					// Nothing was let go: alone again, the owner confirms it.
					p.alone()
					if err := held.approve(f.owner); err != nil {
						t.Errorf("alone again = %v", err)
					}
				})
			})
		}
	}
}

// noticed records who was told of a confirmation.
type noticed struct{ runs, hosts []string }

func (n *noticed) TellPrepareConfirmed(_ context.Context, _ domain.Principal, run string, hosts []string) {
	n.runs, n.hosts = append(n.runs, run), append(n.hosts, hosts...)
}

// The only owner confirms a preparation with a fresh code (ADR-133 §5). It is
// no approval: no rule that asks for a second person accepts it.
func TestTheOnlyOwnerConfirmsAPreparation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, request := range map[string]func(r *HostPrepareRequest){
		"add":    func(r *HostPrepareRequest) { r.Allow = []string{"executor.probe"} },
		"remove": func(r *HostPrepareRequest) { r.Remove = true },
		"drop":   func(r *HostPrepareRequest) { r.Drop = []string{"system.facts"} },
		"unused": func(r *HostPrepareRequest) { r.DropUnused = true },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			onEngines(t, func(t *testing.T, f *managedFixture) {
				p := newPeople(t, f)
				p.alone()
				codes, told := &freshFake{}, &noticed{}
				setDependency(t, f.service, "fresh", codes)
				setDependency(t, f.service, "notices", told)
				op := heldPrepareWith(t, f, 1, request)

				for why, refusal := range map[string]error{"no code": domain.ErrFreshCodeRequired, "a used code": domain.ErrWrongCode,
					"a recovery code": domain.ErrRecoveryCodeNotFresh, "no second factor": domain.ErrFreshCodeNeedsFactor} {
					codes.err = refusal
					if _, err := f.service.ApproveOperation(ctx, f.owner, op.ID); !errors.Is(err, refusal) {
						t.Fatalf("%s: %v, want %v", why, err, refusal)
					}
				}
				codes.err = nil
				asked := len(codes.uses)
				for why, who := range map[string]domain.Principal{"an API token": tokenOf(f.owner), "an operator": f.operator} {
					if _, err := f.service.ApproveOperation(ctx, who, op.ID); err == nil {
						t.Fatalf("%s confirmed it", why)
					}
				}
				if len(codes.uses) != asked || len(told.runs) != 0 {
					t.Fatalf("refusals used %d codes and told %v", len(codes.uses)-asked, told.runs)
				}

				done, err := f.service.ApproveOperation(ctx, f.owner, op.ID)
				if err != nil {
					t.Fatal(err)
				}
				approval := done.Status.Approval
				if approval.Decision != resource.ApprovalConfirmed || !strings.HasPrefix(approval.Note, "confirmed by the only owner") {
					t.Fatalf("approval %+v", approval)
				}
				if done.ApprovedBySecondPerson() || !done.MayPrepareHosts() {
					t.Fatal("a confirmation must let the preparation run and pass for no second person")
				}
				if len(auditedAny(t, f, []string{domain.AuditOperationConfirmed})) != 1 || len(auditedAny(t, f, []string{domain.AuditOperationApproved})) != 0 {
					t.Fatal("it is recorded as an approval")
				}
				if !slices.Equal(told.runs, []string{string(op.ID)}) || len(told.hosts) != 1 {
					t.Fatalf("told %v of %v", told.runs, told.hosts)
				}
			})
		})
	}
}

// A confirmation covers at most 10 hosts, and none beside another owner or
// within 7 days after one was lost.
func TestTheOnlyOwnerPreparesAtMostTenHosts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	p := newPeople(t, f)
	p.alone()
	codes := &freshFake{}
	setDependency(t, f.service, "fresh", codes)
	hosts := approvalHosts(t, f, resource.MaxPrepareHostsAlone+1)
	lists := map[resource.ID]string{}
	for _, id := range hosts {
		lists[id] = ""
	}
	request := HostPrepareRequest{LookID: lookAt(t, f, hosts, lists), HostIDs: hosts, AccessProfileID: sudoProfile(t, f), Allow: []string{"executor.probe"}}
	if _, err := f.service.PrepareHosts(ctx, f.owner, request, false); !errors.Is(err, domain.ErrInvalidInput) || !strings.Contains(err.Error(), "10 hosts") {
		t.Fatalf("11 hosts for one owner: %v", err)
	}

	// Asked for while there were two owners, then left alone.
	anna := p.old("anna")
	made, err := f.service.PrepareHosts(ctx, f.owner, request, false)
	if err != nil {
		t.Fatal(err)
	}
	id := made.Operation.ID
	if _, err := f.service.ApproveOperation(ctx, f.owner, id); !errors.Is(err, resource.ErrSelfApproval) {
		t.Fatalf("beside another owner: %v", err)
	}
	p.raise(f.owner, anna, domain.RoleOperator)
	if _, err := f.service.ApproveOperation(ctx, f.owner, id); !errors.Is(err, domain.ErrOnlyOwnerWait) {
		t.Fatalf("after an owner was lost: %v", err)
	}
	p.alone()
	if _, err := f.service.ApproveOperation(ctx, f.owner, id); !errors.Is(err, resource.ErrPrepareNeedsApproval) {
		t.Fatalf("11 hosts: %v", err)
	}
	if len(codes.uses) != 0 {
		t.Fatalf("refusals used codes %v", codes.uses)
	}
}

// heldPrepareWith is an executor.prepare that f.owner asked for.
func heldPrepareWith(t *testing.T, f *managedFixture, count int, change func(r *HostPrepareRequest)) *resource.Operation {
	t.Helper()
	ctx := context.Background()
	hosts := approvalHosts(t, f, count)
	lists := map[resource.ID]string{}
	for _, id := range hosts {
		lists[id] = "# machinarchy: begin. hosts prepare changes only what stands between these two lines.\n# added with --allow\nsystem.facts\n# machinarchy: end\n"
	}
	request := HostPrepareRequest{LookID: lookAt(t, f, hosts, lists), HostIDs: hosts, AccessProfileID: sudoProfile(t, f)}
	change(&request)
	made, err := f.service.PrepareHosts(ctx, f.owner, request, false)
	if err != nil {
		t.Fatal(err)
	}
	op, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, made.Operation.ID)
	if err != nil || op.Status.State != resource.OperationPendingApproval {
		t.Fatalf("prepare = %+v, %v", op, err)
	}
	return op
}

// Rejecting one's own request stays refused: it can be cancelled.
func TestTheOnlyOwnerDoesNotRejectTheirOwn(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	p := newPeople(t, f)
	p.alone()
	setDependency(t, f.service, "fresh", &freshFake{})
	if err := heldRun(t, f, f.owner).reject(f.owner); !errors.Is(err, resource.ErrSelfApproval) {
		t.Fatalf("rejection = %v", err)
	}
}
