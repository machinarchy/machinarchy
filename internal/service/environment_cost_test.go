package service

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// countingHosts counts what is asked about hosts.
type countingHosts struct {
	resource.HostStore
	one, many *atomic.Int64
}

func (c countingHosts) GetHost(ctx context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.Host, error) {
	c.one.Add(1)
	return c.HostStore.GetHost(ctx, workspace, id)
}

func (c countingHosts) HostEnvironments(ctx context.Context, workspace domain.WorkspaceID, ids []resource.ID) (map[resource.ID]int, error) {
	c.many.Add(1)
	return c.HostStore.HostEnvironments(ctx, workspace, ids)
}

// A stream reads the run every second and checks the role on every read, so
// that check asks once, however many hosts the run has.
func TestFollowingARunAsksForItsEnvironmentsOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	first, err := f.service.GetHost(ctx, f.owner, f.stagingHost)
	if err != nil {
		t.Fatal(err)
	}
	hosts := []resource.ID{f.stagingHost}
	for n := 1; n < resource.MaxOperationTargets; n++ {
		host, err := f.service.CreateHostInEnvironment(ctx, f.owner, f.staging.ID, fmt.Sprintf("many-%d", n), nil, first.Spec)
		if err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, host.Metadata.ID)
	}
	op, err := f.service.SubmitOperation(ctx, f.owner, hosts, run("sleep", "60"))
	if err != nil {
		t.Fatal(err)
	}
	member := f.member
	counting := countingHosts{HostStore: f.service.OperationService.scope.hosts, one: new(atomic.Int64), many: new(atomic.Int64)}
	f.service.OperationService.scope.hosts = counting
	for read := range 3 {
		followed, err := f.service.FollowOperation(ctx, member, op.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !followed.ShowsOutput {
			t.Fatal("the output is hidden from an operator of the environment")
		}
		if one, many := counting.one.Load(), counting.many.Load(); one != 0 || many != int64(read+1) {
			t.Fatalf("after read %d: %d reads of one host, %d of many", read+1, one, many)
		}
	}
	// One host elsewhere closes it.
	f.move(t, hosts[len(hosts)-1], f.production.ID)
	followed, err := f.service.FollowOperation(ctx, member, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if followed.ShowsOutput {
		t.Fatal("the output is shown with a host in production")
	}
}

// countingRevisions counts the versions whose document is read.
type countingRevisions struct {
	resource.ConfigurationRepository
	reads *atomic.Int64
}

func (c countingRevisions) GetConfigurationRevision(ctx context.Context, workspace domain.WorkspaceID, id resource.ID, number uint64) (*resource.ConfigurationRevision, error) {
	c.reads.Add(1)
	return c.ConfigurationRepository.GetConfigurationRevision(ctx, workspace, id, number)
}

// motdVersion is the file /etc/motd with its own text for each number.
func motdVersion(n int) []byte {
	return []byte(fmt.Sprintf("apiVersion: machinarchy.io/config/v1\nitems:\n  - id: motd\n    type: file\n    spec:\n      path: /etc/motd\n      content: version %d\n", n))
}

func TestShowFileReadsABoundedNumberOfVersions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	created, err := s.CreateConfiguration(ctx, f.operator, "motd", motdVersion(1), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	publish := func(n int) {
		if _, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, uint64(n-1), motdVersion(n), nil, nil, false); err != nil {
			t.Fatal(err)
		}
	}
	for n := 2; n <= fileVersionsRead; n++ {
		publish(n)
	}
	file, err := s.ShowFile(ctx, f.reader, "/etc/motd")
	if err != nil {
		t.Fatal(err)
	}
	all := file.Configurations[0]
	if len(all.Changes) != fileVersionsRead || all.OlderVersionsLeftOut || all.Changes[len(all.Changes)-1].Change != FileAdded {
		t.Fatalf("with %d versions: %d changes, left out %v", fileVersionsRead, len(all.Changes), all.OlderVersionsLeftOut)
	}

	latest := fileVersionsRead + 5
	for n := fileVersionsRead + 1; n <= latest; n++ {
		publish(n)
	}
	counting := countingRevisions{ConfigurationRepository: s.ConfigReportService.configurations, reads: new(atomic.Int64)}
	s.ConfigReportService.configurations = counting
	file, err = s.ShowFile(ctx, f.reader, "/etc/motd")
	if err != nil {
		t.Fatal(err)
	}
	some := file.Configurations[0]
	// The newest version is read once for the list of lines, then the window
	// and the version before it, which says what the oldest one changed.
	if reads := counting.reads.Load(); reads > fileVersionsRead+2 {
		t.Errorf("%d versions were read", reads)
	}
	oldest := some.Changes[len(some.Changes)-1]
	if !some.OlderVersionsLeftOut || len(some.Changes) != fileVersionsRead || some.Changes[0].Version != uint64(latest) ||
		oldest.Version != uint64(latest-fileVersionsRead+1) || oldest.Change != FileChanged {
		t.Errorf("left out %v, %d changes, newest %d, oldest %+v", some.OlderVersionsLeftOut, len(some.Changes), some.Changes[0].Version, oldest)
	}
}

// A file that only an assignment of an old version still has keeps its text,
// although that version is not among those read.
func TestShowFileOfAnOldAssignedVersion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	created, err := s.CreateConfiguration(ctx, f.operator, "motd", motdVersion(1), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(created.ID, 1, 5)
	spec.Targets = f.ruleIn(inStaging)
	if _, err := s.CreateConfigAssignment(ctx, f.operator, "old-motd", spec, ""); err != nil {
		t.Fatal(err)
	}
	// Version 2 drops the file; the later ones never have it.
	for n := 2; n <= fileVersionsRead+3; n++ {
		if _, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, uint64(n-1), fileDocument([]string{"issue", "other"}[n%2]), nil, nil, false); err != nil {
			t.Fatal(err)
		}
	}
	file, err := s.ShowFile(ctx, f.operator, "/etc/motd")
	if err != nil {
		t.Fatal(err)
	}
	in := file.Configurations[0]
	if !in.OlderVersionsLeftOut || len(in.Changes) != 0 || in.Version != 1 || in.Text == nil || *in.Text != "version 1" {
		t.Fatalf("%+v", in)
	}
}
