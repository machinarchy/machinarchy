package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ImportExport is a file made from what the server has now (ADR-128 §6).
type ImportExport struct {
	File importfile.File `json:"file"`
	// Files are the normal files that the file names, when a folder was asked for.
	Files []importfile.File `json:"files,omitempty"`
	// LeftOut names the things that the file cannot say, with the reason.
	LeftOut []ImportLeftOut `json:"leftOut,omitempty"`
	Notes   []string        `json:"notes,omitempty"`
}

// ImportLeftOut is one thing that is not in the file.
type ImportLeftOut struct {
	Kind string `json:"kind" enums:"env,host,template,config,assignment"`
	Name string `json:"name"`
	Env  string `json:"env,omitempty"`
	Why  string `json:"why"`
}

const (
	// everything is the name of an export that is not one import.
	everything = "everything"
	// maxExportBytes bounds the documents of one answer.
	maxExportBytes = 8 << 20
)

var errExportTooLarge = fmt.Errorf("%w: this is too much for one file; export one import at a time: machinarchy export NAME", domain.ErrInvalidInput)

// Export writes the file of an import from what the server has now; without a
// name, everything. It holds the programs of templates and the texts of
// configurations, so it is for who may run commands (ADR-128 §7).
func (s *ImportService) Export(ctx context.Context, principal domain.Principal, name string, folder bool) (*ImportExport, error) {
	if err := errors.Join(s.mayRead(principal), notLimited(principal)); err != nil {
		return nil, err
	}
	if !readsConfigTexts(principal) {
		return nil, domain.ErrPermissionDenied
	}
	if s.reader.configurations == nil {
		return nil, errNoImports
	}
	run := &exportRun{importRun: importRun{ImportService: s, ctx: ctx, principal: principal}, export: &ImportExport{}}
	var err error
	if run.envs, err = s.environmentsByName(ctx, principal); err != nil {
		return nil, err
	}
	if run.profiles, err = run.accessProfiles(); err != nil {
		return nil, err
	}
	if name == "" {
		run.out.Name = everything
		err = run.all()
	} else {
		err = run.one(name)
	}
	if err != nil {
		return nil, err
	}
	return run.write(folder), nil
}

// exportRun gathers one export. It reads the server with the words of an
// import, so that the file says what the next import compares.
type exportRun struct {
	importRun
	out    importfile.Import
	export *ImportExport
	bytes  int
	// What the notes speak of.
	keys     int
	pinned   []string
	secrets  []string
	fixed    []string
	defaults []string
}

func (r *exportRun) leave(kind, name, env, why string) {
	r.export.LeftOut = append(r.export.LeftOut, ImportLeftOut{Kind: kind, Name: name, Env: env, Why: why})
}

func (r *exportRun) envName(id int) string {
	for _, environment := range r.envs {
		if environment.ID == id {
			return environment.Name
		}
	}
	return ""
}

// one gathers what belongs to an import.
func (r *exportRun) one(name string) error {
	workspace := r.principal.WorkspaceID
	imported, err := r.imports.GetImport(r.ctx, workspace, name)
	if err != nil {
		return err
	}
	r.out.Name = imported.Name
	things, err := r.imports.ListImportThings(r.ctx, workspace, imported.ID)
	if err != nil {
		return err
	}
	for _, thing := range things {
		switch thing.Kind {
		case ImportEnv:
			for _, environment := range r.envs {
				if environment.ID == parseEnvironmentID(thing.ID) {
					r.env(environment)
				}
			}
		case ImportHost:
			err = take(r.host.hosts.GetHost(r.ctx, workspace, resource.ID(thing.ID)))(r.addHost)
		case ImportTemplate:
			err = take(r.templates.GetRunTemplate(r.ctx, workspace, thing.ID))(r.template)
		case ImportConfig:
			err = take(r.reader.configurations.GetConfiguration(r.ctx, workspace, thing.ID))(r.config)
		case ImportAssignment:
			err = take(r.reader.configurations.GetConfigAssignment(r.ctx, workspace, thing.ID))(r.assignment)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// take passes a thing on; one that is gone meanwhile is no error.
func take[T any](thing *T, err error) func(func(*T) error) error {
	return func(use func(*T) error) error {
		if gone(err) {
			return nil
		}
		if err != nil {
			return err
		}
		return use(thing)
	}
}

// all gathers everything that the workspace has.
func (r *exportRun) all() error {
	for _, environment := range r.envs {
		r.env(environment)
	}
	workspace, configurations := r.principal.WorkspaceID, r.reader.configurations
	if err := each(func(after resource.ID, limit int) ([]resource.Host, error) {
		return r.host.hosts.ListHosts(r.ctx, resource.HostListFilter{WorkspaceID: workspace, After: after, Limit: limit})
	}, func(host *resource.Host) resource.ID { return host.Metadata.ID }, r.addHost); err != nil {
		return err
	}
	if err := each(func(after resource.ID, limit int) ([]resource.RunTemplate, error) {
		return r.templates.ListRunTemplates(r.ctx, workspace, after, limit)
	}, func(template *resource.RunTemplate) resource.ID { return template.ID }, r.template); err != nil {
		return err
	}
	if err := each(func(after resource.ID, limit int) ([]resource.Configuration, error) {
		return configurations.ListConfigurations(r.ctx, workspace, after, limit)
	}, func(configuration *resource.Configuration) resource.ID { return configuration.ID }, r.config); err != nil {
		return err
	}
	if err := each(func(after resource.ID, limit int) ([]resource.ConfigAssignment, error) {
		return configurations.ListConfigAssignments(r.ctx, workspace, after, limit)
	}, func(assignment *resource.ConfigAssignment) resource.ID { return assignment.ID }, r.assignment); err != nil {
		return err
	}
	imports, err := r.imports.ListImports(r.ctx, workspace, "", resource.MaxPageSize)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(imports))
	for _, one := range imports {
		if one.Name != everything {
			names = append(names, one.Name)
		}
	}
	if len(names) > 0 {
		r.note("Some of this belongs to imports (%s). This file can go to another server; for this one, export them by name.", someNames(names))
	}
	return nil
}

// each reads a whole list, page by page.
func each[T any](list func(after resource.ID, limit int) ([]T, error), id func(*T) resource.ID, use func(*T) error) error {
	after := resource.ID("")
	for {
		page, err := list(after, resource.MaxPageSize)
		if err != nil {
			return err
		}
		for i := range page {
			if err := use(&page[i]); err != nil {
				return err
			}
		}
		if len(page) < resource.MaxPageSize {
			return nil
		}
		after = id(&page[len(page)-1])
	}
}

func (r *exportRun) env(environment *domain.Environment) {
	if environment.AccessProfileID != "" {
		r.defaults = append(r.defaults, environment.Name)
	}
	r.out.Envs = append(r.out.Envs, importfile.Env{Name: environment.Name, Description: environment.Description, Protected: environment.Protected})
}

func (r *exportRun) addHost(host *resource.Host) error {
	name, env := host.Metadata.Name, r.envName(host.Metadata.EnvironmentID)
	if env == "" {
		return nil // not one that the principal sees
	}
	switch {
	case host.Spec.Presence == resource.PresenceAbsent:
		r.leave(ImportHost, name, env, "it is being removed")
		return nil
	case host.Spec.AccessTarget.Endpoint == "":
		r.leave(ImportHost, name, env, "it joined by itself, with an agent, and has no address")
		return nil
	}
	if len(host.Spec.AccessTarget.Trust) > 0 {
		r.keys++
	}
	r.out.Hosts = append(r.out.Hosts, importfile.Host{Name: name, Address: host.Spec.AccessTarget.Endpoint, Env: env,
		Access: r.accessName(host.Spec.AccessProfileID), Tags: host.Metadata.Labels})
	return nil
}

func (r *exportRun) template(template *resource.RunTemplate) error {
	latest, err := r.templates.GetRunTemplateRevision(r.ctx, r.principal.WorkspaceID, template.ID, template.LatestRevision)
	if err != nil {
		return err
	}
	if targets := latest.Spec.Targets; targets != nil && len(targets.Include)+len(targets.Exclude)+len(targets.Groups) > 0 {
		r.fixed = append(r.fixed, template.Name)
	}
	r.out.Templates = append(r.out.Templates, importfile.Template{Name: template.Name, Spec: latest.Spec})
	return nil
}

func (r *exportRun) config(configuration *resource.Configuration) error {
	latest, err := r.reader.configurations.GetConfigurationRevision(r.ctx, r.principal.WorkspaceID, configuration.ID, configuration.LatestRevision)
	if err != nil {
		return err
	}
	if r.bytes += len(latest.Document); r.bytes > maxExportBytes {
		return errExportTooLarge
	}
	parsed, err := resource.ParseConfigurationDocument(latest.Document)
	if err != nil {
		return errors.New("read stored configuration revision")
	}
	if len(parsed.SecretRefs) > 0 {
		r.secrets = append(r.secrets, configuration.Name)
	}
	r.out.Configs = append(r.out.Configs, importfile.Config{Name: configuration.Name, Parsed: parsed})
	return nil
}

func (r *exportRun) assignment(assignment *resource.ConfigAssignment) error {
	env, targets, except, ok, err := r.readRule(assignment.Targets)
	if err != nil {
		return err
	}
	if environment := r.envs[strings.ToLower(env)]; environment != nil {
		env = environment.Name
	} else if ok {
		return nil // not one that the principal sees, or it is gone
	}
	if !ok {
		r.leave(ImportAssignment, assignment.Name, "", "a file cannot say its targets: they are not hosts of one environment, or they name groups")
		return nil
	}
	configuration, err := r.reader.configurations.GetConfiguration(r.ctx, r.principal.WorkspaceID, string(assignment.ConfigurationID))
	if err != nil {
		return err
	}
	secrets, err := r.reader.hasSecrets(r.ctx, r.principal.WorkspaceID, configuration.ID, assignment.Revision)
	if err != nil {
		return err
	}
	if secrets {
		r.leave(ImportAssignment, assignment.Name, env, "its configuration needs a secret, so an owner accepts its exact hosts: machinarchy assignments create")
		return nil
	}
	out := importfile.Assignment{Name: assignment.Name, Config: configuration.Name, Env: env, Targets: targets, Except: except, MaxTargets: assignment.MaxTargets,
		Mode: assignment.Mode, MaxBatchSize: assignment.MaxBatchSize, LocalConvergence: assignment.LocalConvergence,
		LocalIntervalSeconds: assignment.LocalIntervalSeconds, LocalWindowSeconds: assignment.LocalWindowSeconds}
	// Without a number it gets the newest version, so any other one is written.
	if assignment.Revision != configuration.LatestRevision {
		out.Revision = assignment.Revision
		r.pinned = append(r.pinned, assignment.Name)
	}
	r.out.Assignments = append(r.out.Assignments, out)
	return nil
}

func (r *exportRun) note(format string, args ...any) {
	r.export.Notes = append(r.export.Notes, fmt.Sprintf(format, args...))
}

// write makes the file. Everything stands in the order of its name, so that two
// exports of the same things are the same text.
func (r *exportRun) write(folder bool) *ImportExport {
	sortByName(r.out.Envs, func(env importfile.Env) string { return env.Name })
	sortByName(r.out.Hosts, func(host importfile.Host) string { return host.Env + "\x00" + host.Name })
	sortByName(r.out.Templates, func(template importfile.Template) string { return template.Name })
	sortByName(r.out.Configs, func(config importfile.Config) string { return config.Name })
	sortByName(r.out.Assignments, func(assignment importfile.Assignment) string { return assignment.Name })
	written := importfile.Write(r.out, folder)
	r.export.File, r.export.Files = written.File, written.Files
	kinds := map[string]string{"envs": ImportEnv, "hosts": ImportHost, "templates": ImportTemplate, "configs": ImportConfig, "assignments": ImportAssignment}
	for _, left := range written.LeftOut {
		r.leave(kinds[left.Section], left.Name, left.Env, left.Why)
	}
	sortByName(r.export.LeftOut, func(left ImportLeftOut) string { return left.Kind + "\x00" + left.Env + "\x00" + left.Name })

	if r.keys > 0 {
		r.note("The approved SSH keys of %s are not in the file. This server keeps them; another one asks for them again.", countHosts(r.keys))
	}
	if len(r.defaults) > 0 {
		r.note("Only an owner gives an environment an access entry for its new hosts, so the file does not say it for: %s", someNames(r.defaults))
	}
	if len(r.secrets) > 0 {
		r.note("Secrets are not in the file. These configurations name some, by an ID that only this server knows: %s", someNames(r.secrets))
	}
	if len(r.pinned) > 0 {
		r.note("These assignments stay on an older version of their configuration, which another server does not have: %s", someNames(r.pinned))
	}
	if len(r.fixed) > 0 {
		r.note("The targets of these templates name hosts or groups of this server: %s", someNames(r.fixed))
	}
	others := len(r.out.Envs) + len(r.out.Templates) + len(r.out.Configs) + len(r.out.Assignments)
	size := len(r.export.File.Text)
	for _, file := range r.export.Files {
		size += len(file.Text)
	}
	if len(r.out.Hosts) > importfile.MaxHosts || others > importfile.MaxOthers || size > importfile.MaxBytes {
		r.note("This is more than one import takes (%d hosts, %d other things, 1 MiB). Split the file, each part with its own name.", importfile.MaxHosts, importfile.MaxOthers)
	}
	return r.export
}

func sortByName[T any](list []T, name func(T) string) {
	slices.SortStableFunc(list, func(a, b T) int { return cmp.Compare(name(a), name(b)) })
}

func countHosts(n int) string {
	if n == 1 {
		return "1 host"
	}
	return fmt.Sprintf("%d hosts", n)
}

// someNames lists the first few names.
func someNames(names []string) string {
	const most = 10
	slices.Sort(names)
	if len(names) > most {
		return strings.Join(names[:most], ", ") + fmt.Sprintf(" and %d more", len(names)-most)
	}
	return strings.Join(names, ", ")
}
