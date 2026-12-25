package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
)

// people adds accounts the way owners do, on a server that is a month old: on
// a new one the first-day rule of ADR-122 would allow everything.
type people struct {
	*managedFixture
	t      *testing.T
	hashes int
}

func newPeople(t *testing.T, f *managedFixture) *people {
	t.Helper()
	p := &people{managedFixture: f, t: t}
	p.serverSince(time.Now().Add(-30 * 24 * time.Hour))
	return p
}

func (p *people) exec(query string, args ...any) {
	p.t.Helper()
	if p.stores.Engine() == store.EnginePostgres {
		for i := range args {
			query = strings.Replace(query, "?", fmt.Sprintf("$%d", i+1), 1)
		}
	}
	if _, err := p.stores.DB.ExecContext(context.Background(), query, args...); err != nil {
		p.t.Fatal(err)
	}
}

// serverSince makes the accounts there are now as old as at.
func (p *people) serverSince(at time.Time) {
	p.t.Helper()
	p.exec(`UPDATE users SET created_at = ?`, stored(at))
}

func stored(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000000000Z") }

// old is an owner nobody set up.
func (p *people) old(name string) domain.Principal {
	p.t.Helper()
	user, err := p.stores.Users.CreateUser(context.Background(), name, "", "hash")
	if err != nil {
		p.t.Fatal(err)
	}
	return p.raise(domain.Principal{}, domain.Principal{UserID: user.ID, WorkspaceID: user.WorkspaceID}, domain.RoleOwner)
}

// add has by add an operator.
func (p *people) add(by domain.Principal, name string) domain.Principal {
	p.t.Helper()
	p.hashes++
	user, err := p.stores.Invitations.AddMember(context.Background(), domain.NewMember{WorkspaceID: by.WorkspaceID, Username: name,
		Role: domain.RoleOperator, CreatedBy: by.UserID, TokenHash: fmt.Sprintf("%064d", p.hashes), ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		p.t.Fatal(err)
	}
	return domain.Principal{UserID: user.ID, WorkspaceID: user.WorkspaceID, Role: domain.RoleOperator}
}

// raise has by give who a role, up or down.
func (p *people) raise(by, who domain.Principal, role domain.Role) domain.Principal {
	p.t.Helper()
	if err := p.stores.Users.UpdateWorkspaceMemberRole(context.Background(), who.WorkspaceID, who.UserID, role, by.UserID); err != nil {
		p.t.Fatal(err)
	}
	who.Role = role
	return who
}

// granted moves every grant to at.
func (p *people) granted(at time.Time) {
	p.t.Helper()
	p.exec(`UPDATE member_grants SET granted_at = ?`, stored(at))
}

// waiting is something that waits for an approval, in one of the places that
// decide one.
type waiting struct {
	approve, reject func(domain.Principal) error
}

// approvalPlaces is every place that records an approval. Each starts what
// waits as f.operator; f.owner is connected to nobody.
var approvalPlaces = map[string]func(t *testing.T, f *managedFixture) waiting{
	"run": func(t *testing.T, f *managedFixture) waiting { return heldRun(t, f, f.operator) },
	"rollout, stage 1": func(t *testing.T, f *managedFixture) waiting {
		setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
		return heldRollout(f, requestRollout(t, f, 2, resource.ConfigRolloutSettings{BatchSize: 1}).RolloutID, resource.RolloutStageFirst)
	},
	"rollout, stage 2": func(t *testing.T, f *managedFixture) waiting {
		return heldRollout(f, waitingForSecondApproval(t, f, time.Now()).ID, resource.RolloutStageSecond)
	},
	"workflow run, before the first step": func(t *testing.T, f *managedFixture) waiting {
		setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
		return heldWorkflow(t, f, newRun(t, f, gatedSteps, 2, 2, 1).ID, "")
	},
	"workflow run, in a step": func(t *testing.T, f *managedFixture) waiting {
		id := newRun(t, f, gatedSteps, 2, 2, 1).ID
		settle(t, f, id, time.Now())
		finishStep(t, f)
		settle(t, f, id, time.Now())
		return heldWorkflow(t, f, id, "confirm")
	},
	"enforcement": func(t *testing.T, f *managedFixture) waiting {
		approvalHosts(t, f, 2)
		setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
		assignment := enforcing(t, f, "motd")
		return waiting{approve: func(who domain.Principal) error {
			_, err := f.service.ApproveConfigEnforcement(context.Background(), who, "enforced", assignment.ResourceVersion)
			return err
		}}
	},
}

func heldRun(t *testing.T, f *managedFixture, requester domain.Principal) waiting {
	t.Helper()
	hosts, err := f.service.ListHosts(context.Background(), f.owner, HostQuery{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	var ids []resource.ID
	for _, host := range hosts.Items {
		ids = append(ids, host.Metadata.ID)
	}
	if len(ids) == 0 {
		ids = approvalHosts(t, f, 2)
	}
	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
	op, err := f.service.SubmitOperation(context.Background(), requester, ids, run("uptime"))
	if err != nil || op.Status.State != resource.OperationPendingApproval {
		t.Fatalf("submit = %+v, %v", op, err)
	}
	return waiting{
		approve: func(who domain.Principal) error {
			_, err := f.service.ApproveOperation(context.Background(), who, op.ID)
			return err
		},
		reject: func(who domain.Principal) error {
			_, err := f.service.RejectOperation(context.Background(), who, op.ID)
			return err
		},
	}
}

func heldRollout(f *managedFixture, id resource.ID, stage int) waiting {
	return waiting{
		approve: func(who domain.Principal) error {
			_, err := f.service.ApproveConfigRollout(context.Background(), who, id, stage)
			return err
		},
		reject: func(who domain.Principal) error {
			_, err := f.service.RejectConfigRollout(context.Background(), who, id, stage)
			return err
		},
	}
}

func heldWorkflow(t *testing.T, f *managedFixture, id resource.ID, step string) waiting {
	t.Helper()
	held, err := f.service.WorkflowRunService.workflowRuns.GetWorkflowRun(context.Background(), f.owner.WorkspaceID, id)
	if err != nil || held.State != resource.WorkflowRunPendingApproval {
		t.Fatalf("workflow run = %+v, %v", held, err)
	}
	return waiting{
		approve: func(who domain.Principal) error {
			_, err := f.service.ApproveWorkflowRun(context.Background(), who, id, step)
			return err
		},
		reject: func(who domain.Principal) error {
			_, err := f.service.RejectWorkflowRun(context.Background(), who, id, step)
			return err
		},
	}
}

// The four ways around the approval in ADR-122, in every place that approves:
// refused, with nothing recorded, so that somebody else can still decide.
func TestOnePersonCannotApproveWithASecondAccount(t *testing.T) {
	t.Parallel()
	ways := map[string]struct {
		set  func(p *people, anna domain.Principal) (requester, approver domain.Principal)
		text string
	}{
		"the requester added and raised the approver": {func(p *people, anna domain.Principal) (domain.Principal, domain.Principal) {
			return anna, p.raise(anna, p.add(anna, "ben"), domain.RoleOwner)
		}, "anna set up ben on "},
		"turned round": {func(p *people, anna domain.Principal) (domain.Principal, domain.Principal) {
			return p.add(anna, "ben"), anna
		}, "anna set up ben on "},
		"two new accounts": {func(p *people, anna domain.Principal) (domain.Principal, domain.Principal) {
			return p.add(anna, "ben"), p.raise(anna, p.add(anna, "cleo"), domain.RoleOwner)
		}, "anna set up cleo on "},
		"one step further": {func(p *people, anna domain.Principal) (domain.Principal, domain.Principal) {
			ben := p.raise(anna, p.add(anna, "ben"), domain.RoleOwner)
			return anna, p.raise(ben, p.add(ben, "cleo"), domain.RoleOwner)
		}, "ben set up cleo on "},
	}
	for place, hold := range approvalPlaces {
		for way, tc := range ways {
			t.Run(place+"/"+way, func(t *testing.T) {
				t.Parallel()
				onEngines(t, func(t *testing.T, f *managedFixture) {
					p := newPeople(t, f)
					requester, approver := tc.set(p, p.old("anna"))
					f.operator = requester
					held := hold(t, f)
					err := held.approve(approver)
					var refusal *domain.OnePersonError
					if !errors.As(err, &refusal) || !strings.Contains(err.Error(), tc.text) {
						t.Fatalf("approval = %v, want a refusal with %q", err, tc.text)
					}
					if wait := time.Until(refusal.From); wait < 7*24*time.Hour-time.Hour || wait > 7*24*time.Hour {
						t.Errorf("may approve in %s, want 7 days", wait)
					}
					// An owner outside the trail approves at once.
					if err := held.approve(f.owner); err != nil {
						t.Errorf("an unconnected owner = %v", err)
					}
				})
			})
		}
	}
}

// Rejecting starts nothing, so it never waits.
func TestRejectingNeverWaits(t *testing.T) {
	t.Parallel()
	for place, hold := range approvalPlaces {
		if place == "enforcement" {
			continue // has no rejection
		}
		t.Run(place, func(t *testing.T) {
			t.Parallel()
			f := newManagedFixture(t)
			p := newPeople(t, f)
			anna := p.old("anna")
			f.operator = p.add(anna, "ben")
			held := hold(t, f)
			if err := held.approve(anna); !errors.Is(err, domain.ErrOnePerson) {
				t.Fatalf("approval = %v", err)
			}
			if err := held.reject(anna); err != nil {
				t.Fatalf("rejection = %v", err)
			}
		})
	}
}

// When it cannot be read who set up whom, nothing is approved.
func TestApprovalFailsWithoutTheGrants(t *testing.T) {
	t.Parallel()
	for place, hold := range approvalPlaces {
		t.Run(place, func(t *testing.T) {
			t.Parallel()
			f := newManagedFixture(t)
			p := newPeople(t, f)
			p.add(p.old("anna"), "ben") // so that the first account is asked for
			held := hold(t, f)
			down := errors.New("storage is down")
			for name, grants := range map[string]domain.MemberGrantStore{
				"no store": nil, "no grants": failingGrants{f.stores.MemberGrants, down, nil}, "no first account": failingGrants{f.stores.MemberGrants, nil, down},
			} {
				if grants == nil {
					setDependency(t, f.service, "memberGrants", nil)
				} else {
					setDependency(t, f.service, "memberGrants", grants)
				}
				if err := held.approve(f.owner); err == nil || grants != nil && !errors.Is(err, down) {
					t.Fatalf("%s: approval = %v, want the failure", name, err)
				}
			}
			setDependency(t, f.service, "memberGrants", f.stores.MemberGrants)
			if err := held.approve(f.owner); err != nil {
				t.Fatalf("afterwards = %v; the failed approvals must have changed nothing", err)
			}
		})
	}
}

type failingGrants struct {
	domain.MemberGrantStore
	list, first error
}

func (g failingGrants) ListMemberGrants(ctx context.Context, workspaceID domain.WorkspaceID, since time.Time) ([]domain.MemberGrant, error) {
	if g.list != nil {
		return nil, g.list
	}
	return g.MemberGrantStore.ListMemberGrants(ctx, workspaceID, since)
}

func (g failingGrants) FirstAccountCreatedAt(ctx context.Context) (time.Time, error) {
	if g.first != nil {
		return time.Time{}, g.first
	}
	return g.MemberGrantStore.FirstAccountCreatedAt(ctx)
}

// Who started a rollout or workflow run and who last resumed it both count.
func TestApprovalLooksAtStarterAndResumer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pauseAndResume := map[string]func(t *testing.T, f *managedFixture, resumer domain.Principal) waiting{
		"rollout": func(t *testing.T, f *managedFixture, resumer domain.Principal) waiting {
			now := time.Now()
			id := canaryDone(t, f, resource.ConfigRolloutSettings{}, now).ID
			if _, err := f.service.PauseConfigRollout(ctx, f.operator, id); err != nil {
				t.Fatal(err)
			}
			if _, err := f.service.ResumeConfigRollout(ctx, resumer, id); err != nil {
				t.Fatal(err)
			}
			stepRollout(t, f, id, now)
			return heldRollout(f, id, resource.RolloutStageSecond)
		},
		"workflow run": func(t *testing.T, f *managedFixture, resumer domain.Principal) waiting {
			id := newRun(t, f, gatedSteps, 2, 2, 1).ID
			if _, err := f.service.PauseWorkflowRun(ctx, f.operator, id); err != nil {
				t.Fatal(err)
			}
			if _, err := f.service.ResumeWorkflowRun(ctx, resumer, id); err != nil {
				t.Fatal(err)
			}
			settle(t, f, id, time.Now())
			finishStep(t, f)
			settle(t, f, id, time.Now())
			return heldWorkflow(t, f, id, "confirm")
		},
	}
	for place, hold := range pauseAndResume {
		t.Run(place, func(t *testing.T) {
			t.Parallel()
			onEngines(t, func(t *testing.T, f *managedFixture) {
				p := newPeople(t, f)
				anna, dan := p.old("anna"), p.old("dan")
				ben, eve := p.add(anna, "ben"), p.add(dan, "eve")
				f.operator = ben
				held := hold(t, f, eve)
				for name, who := range map[string]domain.Principal{"set up the starter": anna, "set up the resumer": dan} {
					if err := held.approve(who); !errors.Is(err, domain.ErrOnePerson) {
						t.Errorf("approval by the owner who %s = %v", name, err)
					}
				}
				if err := held.approve(f.owner); err != nil {
					t.Errorf("an unconnected owner = %v", err)
				}
			})
		})
	}
}

// How long the wait is, and what does not end it.
func TestHowLongTwoAccountsCountAsOnePerson(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	refused := func(t *testing.T, name string, err error) {
		t.Helper()
		if !errors.Is(err, domain.ErrOnePerson) {
			t.Fatalf("%s: approval = %v, want a refusal", name, err)
		}
	}
	allowed := func(t *testing.T, name string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: approval = %v, want none", name, err)
		}
	}

	t.Run("7 days to the second", func(t *testing.T) {
		t.Parallel()
		onEngines(t, func(t *testing.T, f *managedFixture) {
			p := newPeople(t, f)
			anna := p.old("anna")
			held := heldRun(t, f, p.add(anna, "ben"))
			now := time.Now().UTC().Truncate(time.Second)
			f.service.clock = func() time.Time { return now }
			p.granted(now.Add(-7*day + time.Second))
			err := held.approve(anna)
			refused(t, "one second before", err)
			if want := "you can from " + now.Add(time.Second+time.Minute-1).Truncate(time.Minute).Format("2006-01-02 15:04") + " UTC"; !strings.HasSuffix(err.Error(), want) {
				t.Errorf("text = %q, want %q at the end", err, want)
			}
			p.granted(now.Add(-7 * day))
			allowed(t, "after 7 days", held.approve(anna))
		})
	})

	t.Run("the first day of the server", func(t *testing.T) {
		t.Parallel()
		onEngines(t, func(t *testing.T, f *managedFixture) {
			p := newPeople(t, f)
			anna := p.old("anna")
			ben := p.add(anna, "ben")
			since := time.Now().Add(-3 * day)
			p.serverSince(since)
			p.granted(since.Add(day))
			refused(t, "added after the first day", heldRun(t, f, ben).approve(anna))
			p.granted(since.Add(day - time.Second))
			allowed(t, "added on the first day", heldRun(t, f, ben).approve(anna))
		})
	})

	t.Run("the account in the middle is removed", func(t *testing.T) {
		t.Parallel()
		onEngines(t, func(t *testing.T, f *managedFixture) {
			p := newPeople(t, f)
			anna := p.old("anna")
			ben := p.raise(anna, p.add(anna, "ben"), domain.RoleOwner)
			cleo := p.raise(ben, p.add(ben, "cleo"), domain.RoleOwner)
			if err := f.stores.Users.RemoveWorkspaceMember(context.Background(), ben.WorkspaceID, ben.UserID); err != nil {
				t.Fatal(err)
			}
			refused(t, "cleo", heldRun(t, f, anna).approve(cleo))
		})
	})

	t.Run("two accounts raise each other", func(t *testing.T) {
		t.Parallel()
		onEngines(t, func(t *testing.T, f *managedFixture) {
			p := newPeople(t, f)
			anna, dan := p.old("anna"), p.old("dan")
			dan = p.raise(anna, p.raise(anna, dan, domain.RoleOperator), domain.RoleOwner)
			anna = p.raise(dan, p.raise(dan, anna, domain.RoleOperator), domain.RoleOwner)
			refused(t, "anna", heldRun(t, f, dan).approve(anna))
			refused(t, "dan", heldRun(t, f, anna).approve(dan))
		})
	})

	t.Run("a new activation link for an old account", func(t *testing.T) {
		t.Parallel()
		onEngines(t, func(t *testing.T, f *managedFixture) {
			p := newPeople(t, f)
			anna, carl := p.old("anna"), p.old("carl")
			ben := p.add(carl, "ben")
			p.granted(time.Now().Add(-8 * day))
			if err := f.stores.Invitations.ReissueMemberLink(context.Background(), ben.WorkspaceID, ben.UserID, anna.UserID,
				strings.Repeat("a", 64), time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			refused(t, "whoever issued the link", heldRun(t, f, ben).approve(anna))
			allowed(t, "whoever added the account 8 days ago", heldRun(t, f, ben).approve(carl))
		})
	})

	t.Run("an old owner is lowered and raised again", func(t *testing.T) {
		t.Parallel()
		onEngines(t, func(t *testing.T, f *managedFixture) {
			p := newPeople(t, f)
			anna, dan, eve := p.old("anna"), p.old("dan"), p.old("eve")
			dan = p.raise(anna, p.raise(anna, dan, domain.RoleReader), domain.RoleOwner)
			refused(t, "a change of who raised them", heldRun(t, f, anna).approve(dan))
			allowed(t, "a change of somebody else", heldRun(t, f, eve).approve(dan))
		})
	})
}
