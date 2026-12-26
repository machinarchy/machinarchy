package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

// TestImportInOneStep saves every kind that an import knows in one transaction:
// all of it, or nothing after an error at the end. A function that reads over a
// second connection waits forever on SQLite, so there is a time limit.
func TestImportInOneStep(t *testing.T) {
	for _, engine := range availableEngines(t) {
		t.Run(engine, func(t *testing.T) {
			f := newFixture(t, engine)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			hosts := f.stores.ResourceHosts.(resource.HostRepository)
			configs := f.stores.ResourceHosts.(resource.ConfigurationRepository)
			templates := f.stores.ResourceHosts.(resource.RunTemplateRepository)
			tables := []string{"environments", "managed_hosts", "configurations", "configuration_revisions", "config_assignments", "run_templates", "run_template_revisions", "audit_events"}
			counts := func() map[string]int {
				m := map[string]int{}
				for _, table := range tables {
					m[table] = countRows(t, f, "SELECT COUNT(*) FROM "+table)
				}
				return m
			}
			save := func(name string, nHosts int, fail error) error {
				return txn.Run(ctx, f.stores.DB, slog.New(slog.DiscardHandler), "import", func(ctx context.Context, _ *sql.Tx) error {
					env := &domain.Environment{WorkspaceID: 1, Name: name}
					if err := f.stores.Environments.CreateEnvironment(ctx, env); err != nil {
						return fmt.Errorf("environment: %w", err)
					}
					var last *resource.Host
					var lastAssignment *resource.ConfigAssignment
					var lastTemplate *resource.RunTemplate
					for i := range nHosts {
						host, err := resource.NewHost(1, env.ID, fmt.Sprintf("%s-%03d", name, i), map[string]string{"tier": "web", "zone": "a"}, resource.HostSpec{}, time.Now())
						if err != nil {
							return err
						}
						if err := hosts.CreateHost(ctx, host); err != nil {
							return fmt.Errorf("host: %w", err)
						}
						last = host
					}
					for i := range 10 {
						template, first, err := resource.NewRunTemplate(1, fmt.Sprintf("%s-t%d", name, i), resource.RunTemplateSpec{Program: "df", Args: nil, TimeoutSeconds: 60}, 1, time.Now())
						if err != nil {
							return err
						}
						if err := templates.CreateRunTemplate(ctx, template, first); err != nil {
							return fmt.Errorf("template: %w", err)
						}
						lastTemplate = template
						configuration, revision, err := resource.NewConfiguration(1, fmt.Sprintf("%s-c%d", name, i), parsedFile(t, "/etc/a"), 1, time.Now())
						if err != nil {
							return err
						}
						if err := configs.CreateConfiguration(ctx, configuration, revision); err != nil {
							return fmt.Errorf("configuration: %w", err)
						}
						if err := configs.PublishConfigurationRevision(ctx, resource.NewConfigurationRevision(1, configuration.ID, 2, parsedFile(t, "/etc/b"), 1, time.Now())); err != nil {
							return fmt.Errorf("second revision: %w", err)
						}
						assignment, err := resource.NewConfigAssignment(1, fmt.Sprintf("%s-a%d", name, i), resource.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Revision: 2,
							Mode: resource.ModeDetect, MaxTargets: 100, Targets: domain.TargetRule{Selector: "tier=web"}}, 1, time.Now())
						if err != nil {
							return err
						}
						if err := configs.CreateConfigAssignment(ctx, assignment); err != nil {
							return fmt.Errorf("assignment: %w", err)
						}
						lastAssignment = assignment
					}
					// Changing what exists, in the same step.
					if err := hosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{WorkspaceID: 1, ID: last.Metadata.ID, ExpectedRevision: last.Metadata.Revision,
						Name: last.Metadata.Name, EnvironmentID: env.ID, Labels: map[string]string{"tier": "db"}, Now: time.Now()}); err != nil {
						return fmt.Errorf("change tags: %w", err)
					}
					if err := hosts.UpdateHostSpec(ctx, resource.UpdateHostSpecCommand{WorkspaceID: 1, ID: last.Metadata.ID, ExpectedRevision: last.Metadata.Revision + 1,
						ExpectedGeneration: last.Metadata.Generation, Spec: resource.HostSpec{AccessTarget: resource.HostAccessTarget{Endpoint: "10.0.0.9:22"}}, Now: time.Now()}); err != nil {
						return fmt.Errorf("change address: %w", err)
					}
					lastAssignment.MaxTargets = 50
					if err := configs.UpdateConfigAssignment(ctx, lastAssignment, 1); err != nil {
						return fmt.Errorf("change assignment: %w", err)
					}
					next, err := resource.NewRunTemplateRevision(1, lastTemplate.ID, 2, resource.RunTemplateSpec{Program: "uptime", TimeoutSeconds: 60}, 1, time.Now())
					if err != nil {
						return err
					}
					if err := templates.PublishRunTemplateRevision(ctx, next); err != nil {
						return fmt.Errorf("change template: %w", err)
					}
					return fail
				})
			}
			before := counts()
			boom := errors.New("the last line of the file is refused")
			if err := save("shop", 100, boom); !errors.Is(err, boom) {
				t.Fatalf("want the refusal, got %v", err)
			}
			for table, n := range counts() {
				if n != before[table] {
					t.Errorf("%s: %d rows stayed after a refused import", table, n-before[table])
				}
			}
			if err := save("shop", 100, nil); err != nil {
				t.Fatal(err)
			}
			if got := counts()["managed_hosts"] - before["managed_hosts"]; got != 100 {
				t.Fatalf("%d hosts after an import of 100", got)
			}
			if err := save("shop", 1, nil); err == nil {
				t.Fatal("the same names twice were accepted")
			}
			// Several at once, beside ordinary writes.
			var wait sync.WaitGroup
			failed := make([]error, 6)
			for i := range failed {
				wait.Go(func() { failed[i] = save(fmt.Sprintf("team%d", i), 20, nil) })
			}
			for i := range 20 {
				wait.Go(func() {
					host, err := resource.NewHost(1, 0, fmt.Sprintf("byhand-%d", i), map[string]string{"tier": "db"}, resource.HostSpec{}, time.Now())
					if err == nil {
						err = hosts.CreateHost(ctx, host)
					}
					if err != nil {
						t.Errorf("a host by hand: %v", err)
					}
				})
			}
			wait.Wait()
			for i, err := range failed {
				if err != nil {
					t.Errorf("import %d at the same time: %v", i, err)
				}
			}
			if v, err := f.stores.Audit.VerifyAuditChain(ctx, 1); err != nil || !v.Valid {
				t.Fatalf("audit chain: %+v %v", v, err)
			}
		})
	}
}

// TestImportFunctionsShareOneTransaction calls every store function that an
// import needs inside one transaction. Each has to see what the step wrote
// before it. One that reads over the pool gets no connection on SQLite, and on
// PostgreSQL it finds nothing. A function that an import starts to use belongs
// here too.
func TestImportFunctionsShareOneTransaction(t *testing.T) {
	for _, engine := range availableEngines(t) {
		t.Run(engine, func(t *testing.T) {
			f := newFixture(t, engine)
			all, stop := context.WithTimeout(context.Background(), 30*time.Second)
			defer stop()
			hosts := f.stores.ResourceHosts.(resource.HostRepository)
			access := f.stores.ResourceHosts.(resource.AccessProfileRepository)
			groups := f.stores.ResourceHosts.(resource.HostGroupRepository)
			configs := f.stores.ResourceHosts.(resource.ConfigurationRepository)
			templates := f.stores.ResourceHosts.(resource.RunTemplateRepository)
			schedules := f.stores.ResourceHosts.(resource.ScheduleRepository)
			events := countRows(t, f, "SELECT COUNT(*) FROM audit_events")
			now := time.Now()
			err := txn.Run(all, f.stores.DB, slog.New(slog.DiscardHandler), "import", func(ctx context.Context, _ *sql.Tx) error {
				env := &domain.Environment{WorkspaceID: 1, Name: "shop"}
				if err := f.stores.Environments.CreateEnvironment(ctx, env); err != nil {
					return err
				}
				host, err := resource.NewHost(1, env.ID, "web-01", map[string]string{"tier": "web"}, resource.HostSpec{AccessTarget: resource.HostAccessTarget{Endpoint: "10.0.0.9:22"}}, now)
				if err != nil {
					return err
				}
				template, firstTemplate, err := resource.NewRunTemplate(1, "disk", resource.RunTemplateSpec{Program: "df", TimeoutSeconds: 60}, 1, now)
				if err != nil {
					return err
				}
				configuration, firstRevision, err := resource.NewConfiguration(1, "nginx", parsedFile(t, "/etc/a"), 1, now)
				if err != nil {
					return err
				}
				assignment, err := resource.NewConfigAssignment(1, "web-nginx", resource.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Revision: 1,
					Mode: resource.ModeDetect, MaxTargets: 10, Targets: domain.TargetRule{Selector: "tier=web"}}, 1, now)
				if err != nil {
					return err
				}
				for _, step := range []struct {
					name string
					call func() error
				}{
					{"GetEnvironmentByID", func() error {
						_, err := f.stores.Environments.GetEnvironmentByID(ctx, 1, env.ID)
						return err
					}},
					{"ListEnvironments", func() error {
						found, err := f.stores.Environments.ListEnvironments(ctx, 1)
						return oneNamed(found, err, func(e *domain.Environment) bool { return e.Name == "shop" })
					}},
					{"UpdateEnvironment", func() error {
						_, err := f.stores.Environments.UpdateEnvironment(ctx, domain.EnvironmentChange{WorkspaceID: 1, ID: env.ID, Name: "shop", Description: "the shop"})
						return err
					}},
					{"CreateHost", func() error { return hosts.CreateHost(ctx, host) }},
					{"GetHost", func() error { _, err := hosts.GetHost(ctx, 1, host.Metadata.ID); return err }},
					{"ListHosts", func() error {
						found, err := hosts.ListHosts(ctx, resource.HostListFilter{WorkspaceID: 1, Lookup: []string{"web-01"}})
						return oneNamed(found, err, func(h resource.Host) bool { return h.Metadata.Name == "web-01" })
					}},
					{"TrustHostKeys", func() error {
						return hosts.TrustHostKeys(ctx, resource.TrustHostKeysCommand{WorkspaceID: 1, ID: host.Metadata.ID, ExpectedRevision: host.Metadata.Revision,
							Fingerprints: []string{"SHA256:" + strings.Repeat("A", 43)}, Source: "owner", Now: now})
					}},
					{"ListHostFacts", func() error {
						_, err := f.stores.ResourceHosts.ListHostFacts(ctx, 1, []resource.ID{host.Metadata.ID})
						return err
					}},
					{"ListPackageSelections", func() error {
						_, err := f.stores.ResourceHosts.ListPackageSelections(ctx, 1, []resource.ID{host.Metadata.ID}, []string{"openssl"})
						return err
					}},
					{"GetHostRootExecutor", func() error {
						_, err := f.stores.ResourceHosts.GetHostRootExecutor(ctx, 1, host.Metadata.ID)
						if !errors.Is(err, resource.ErrHostRootExecutorNotFound) {
							return fmt.Errorf("want not found, got %w", err)
						}
						return nil
					}},
					{"ListAccessProfiles", func() error { _, err := access.ListAccessProfiles(ctx, 1, "", 10); return err }},
					{"GetAccessProfile", func() error { return missing(access.GetAccessProfile(ctx, 1, host.Metadata.ID)) }},
					{"GetAccessProfileRevision", func() error { return missing(access.GetAccessProfileRevision(ctx, 1, host.Metadata.ID, 1)) }},
					{"GetHostGroup", func() error { return missing(groups.GetHostGroup(ctx, 1, "none")) }},
					{"ListHostGroups", func() error { _, err := groups.ListHostGroups(ctx, 1, "", 10); return err }},
					{"ListSchedules", func() error { _, err := schedules.ListSchedules(ctx, 1, "", 10); return err }},
					{"CreateRunTemplate", func() error { return templates.CreateRunTemplate(ctx, template, firstTemplate) }},
					{"GetRunTemplate", func() error { _, err := templates.GetRunTemplate(ctx, 1, "disk"); return err }},
					{"ListRunTemplates", func() error {
						found, err := templates.ListRunTemplates(ctx, 1, "", 10)
						return oneNamed(found, err, func(v resource.RunTemplate) bool { return v.Name == "disk" })
					}},
					{"GetRunTemplateRevision", func() error { _, err := templates.GetRunTemplateRevision(ctx, 1, template.ID, 1); return err }},
					{"CreateConfiguration", func() error { return configs.CreateConfiguration(ctx, configuration, firstRevision) }},
					{"GetConfiguration", func() error { _, err := configs.GetConfiguration(ctx, 1, "nginx"); return err }},
					{"ListConfigurations", func() error {
						found, err := configs.ListConfigurations(ctx, 1, "", 10)
						return oneNamed(found, err, func(v resource.Configuration) bool { return v.Name == "nginx" })
					}},
					{"GetConfigurationRevision", func() error { _, err := configs.GetConfigurationRevision(ctx, 1, configuration.ID, 1); return err }},
					{"FindConfigurationRevision", func() error {
						_, err := configs.FindConfigurationRevision(ctx, 1, configuration.ID, firstRevision.SHA256)
						return err
					}},
					{"ListConfigurationRevisions", func() error {
						_, err := configs.ListConfigurationRevisions(ctx, 1, configuration.ID, 0, 10)
						return err
					}},
					{"CreateConfigAssignment", func() error { return configs.CreateConfigAssignment(ctx, assignment) }},
					{"GetConfigAssignment", func() error { _, err := configs.GetConfigAssignment(ctx, 1, "web-nginx"); return err }},
					{"ListConfigAssignments", func() error {
						found, err := configs.ListConfigAssignments(ctx, 1, "", 10)
						return oneNamed(found, err, func(v resource.ConfigAssignment) bool { return v.Name == "web-nginx" })
					}},
					// And back, as "imports remove" does.
					{"DeleteConfigAssignment", func() error { return configs.DeleteConfigAssignment(ctx, 1, assignment.ID, 1) }},
					{"DeleteConfiguration", func() error { return configs.DeleteConfiguration(ctx, 1, configuration.ID, 1) }},
					{"DeleteRunTemplate", func() error { return templates.DeleteRunTemplate(ctx, 1, template.ID) }},
					{"UpdateHostSpec", func() error {
						current, err := hosts.GetHost(ctx, 1, host.Metadata.ID)
						if err != nil {
							return err
						}
						spec := current.Spec
						spec.Presence = resource.PresenceAbsent
						return hosts.UpdateHostSpec(ctx, resource.UpdateHostSpecCommand{WorkspaceID: 1, ID: host.Metadata.ID,
							ExpectedRevision: current.Metadata.Revision, ExpectedGeneration: current.Metadata.Generation, Spec: spec, Now: now})
					}},
					{"DeleteEnvironment", func() error {
						if err := f.stores.Environments.DeleteEnvironment(ctx, 1, env.ID); !errors.Is(err, domain.ErrEnvironmentInUse) {
							return fmt.Errorf("with a host in it: %w", err)
						}
						empty := &domain.Environment{WorkspaceID: 1, Name: "empty"}
						if err := f.stores.Environments.CreateEnvironment(ctx, empty); err != nil {
							return err
						}
						return f.stores.Environments.DeleteEnvironment(ctx, 1, empty.ID)
					}},
				} {
					if err := step.call(); err != nil {
						return fmt.Errorf("%s: %w", step.name, err)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			// env, host, key, template, configuration, assignment, the three deletions,
			// the host's end, and the empty environment coming and going.
			if got := countRows(t, f, "SELECT COUNT(*) FROM audit_events") - events; got != 12 {
				t.Errorf("%d audit events, want 12", got)
			}
			if v, err := f.stores.Audit.VerifyAuditChain(all, 1); err != nil || !v.Valid {
				t.Fatalf("audit chain: %+v %v", v, err)
			}
		})
	}
}

func oneNamed[T any](found []T, err error, is func(T) bool) error {
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(found, is) {
		return errors.New("does not see what the same step wrote")
	}
	return nil
}

// missing passes when the lookup answered that there is no such thing.
func missing[T any](_ T, err error) error {
	if errors.Is(err, resource.ErrAccessProfileNotFound) || errors.Is(err, resource.ErrHostGroupNotFound) {
		return nil
	}
	return fmt.Errorf("want not found, got %w", err)
}
