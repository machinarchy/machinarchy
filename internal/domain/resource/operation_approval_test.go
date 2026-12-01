package resource

import (
	"errors"
	"testing"
	"time"
)

func approvalOperation(t *testing.T) *Operation {
	t.Helper()
	host, _ := NewResourceID()
	op, err := NewRunOperation(1, ActorRef{UserID: 7}, OperationSpec{Targets: []OperationTargetSpec{{HostID: host, HostGeneration: 1, DisplayName: "web-1"}},
		Run: &RunSpec{Argv: []string{"reboot"}, TimeoutSeconds: 30, Concurrency: 1}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := op.RequireApproval(time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return op
}

func TestApprovalTransitions(t *testing.T) {
	now := time.Now()
	op := approvalOperation(t)
	if op.Status.State != OperationPendingApproval || op.Status.Approval == nil {
		t.Fatalf("state after RequireApproval = %s", op.Status.State)
	}
	// A pending run cannot start.
	if err := op.Start(now); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("Start of a pending run = %v", err)
	}
	if err := op.RequireApproval(now.Add(time.Hour)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("second RequireApproval = %v", err)
	}
	if err := op.Approve(9, now); err != nil {
		t.Fatal(err)
	}
	if op.Status.State != OperationQueued || op.Status.Approval.Decision != ApprovalApproved || op.Status.Approval.DecidedByUserID != 9 || op.Revision != 2 {
		t.Fatalf("approved = %s %+v rev %d", op.Status.State, op.Status.Approval, op.Revision)
	}
	if err := op.Validate(); err != nil {
		t.Fatalf("approved run is invalid: %v", err)
	}
	for name, decide := range map[string]func() error{
		"approve again": func() error { return op.Approve(9, now) },
		"reject":        func() error { return op.Reject(9, now) },
		"expire":        func() error { return op.ExpireApproval(now) },
	} {
		if err := decide(); !errors.Is(err, ErrNotPendingApproval) {
			t.Errorf("%s after approval = %v, want ErrNotPendingApproval", name, err)
		}
	}
	if err := op.Start(now); err != nil {
		t.Fatalf("Start after approval = %v", err)
	}
}

func TestRejectAndExpireCancelWithoutRunning(t *testing.T) {
	now := time.Now()
	for name, decide := range map[string]func(*Operation) error{
		"reject": func(o *Operation) error { return o.Reject(9, now) },
		"expire": func(o *Operation) error { return o.ExpireApproval(now) },
		"cancel": func(o *Operation) error { return o.RequestCancel(now) },
	} {
		op := approvalOperation(t)
		if err := decide(op); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if op.Status.State != OperationCancelled || op.FinishedAt == nil || op.StartedAt != nil || op.Status.Targets[0].State != TargetCancelled {
			t.Errorf("%s: state %s finished %v targets %v", name, op.Status.State, op.FinishedAt, op.Status.Targets[0].State)
		}
		if err := op.Validate(); err != nil {
			t.Errorf("%s: invalid after: %v", name, err)
		}
	}
}

func TestPendingApprovalNeedsItsRecord(t *testing.T) {
	op := approvalOperation(t)
	op.Status.Approval = nil
	if err := op.Validate(); err == nil {
		t.Fatal("a pending run without an approval record validated")
	}
	if err := (*Operation)(nil).RequireApproval(time.Now()); err == nil {
		t.Fatal("nil operation accepted")
	}
	queued := approvalOperation(t)
	queued.Status.State = OperationQueued
	queued.Status.Approval = nil
	if err := queued.RequireApproval(time.Time{}); err == nil {
		t.Fatal("a zero expiry was accepted")
	}
}
