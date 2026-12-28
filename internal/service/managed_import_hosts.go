package service

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func (r *importRun) saveHosts() error {
	for _, host := range r.file.Hosts {
		environment := r.env(host.Place, host.Env)
		if environment == nil {
			continue
		}
		current, err := r.hostNamed(environment.ID, host.Name)
		if err != nil {
			return err
		}
		if current == nil {
			err = r.newHost(host, environment)
		} else {
			err = r.changeHost(host, environment, current)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// hostNamed finds a host by its name, in one environment or, with 0, in any.
func (r *importRun) hostNamed(environmentID int, name string) (*resource.Host, error) {
	filter := resource.HostListFilter{WorkspaceID: r.principal.WorkspaceID, EnvironmentID: environmentID, Lookup: []string{name}, Limit: resource.MaxPageSize}
	for {
		page, err := r.host.hosts.ListHosts(r.ctx, filter)
		if err != nil {
			return nil, err
		}
		for i := range page {
			if strings.EqualFold(page[i].Metadata.Name, name) && (environmentID == 0 || page[i].Metadata.EnvironmentID == environmentID) {
				return &page[i], nil
			}
		}
		if len(page) < filter.Limit {
			return nil, nil
		}
		filter.After = page[len(page)-1].Metadata.ID
	}
}

// accessOf finds the access entry that a line names, for a host that has
// current. ok is false after a mistake.
func (r *importRun) accessOf(host importfile.Host, current resource.ID) (id resource.ID, ok bool) {
	if host.Access == "" {
		return current, true
	}
	if host.Access != importfile.NoAccess {
		for _, profile := range r.profiles {
			if profile.Name == host.Access {
				id = profile.ID
			}
		}
	}
	if id == current && (id != "" || host.Access == importfile.NoAccess) {
		return id, true
	}
	// Whoever is no owner does not learn here which entries there are.
	if !ownsAccess(r.principal) {
		r.wrong(host.Place, "access", "only an owner can say with which access entry a host is reached")
		return "", false
	}
	if id == "" && host.Access != importfile.NoAccess {
		names := make([]string, len(r.profiles))
		for i, profile := range r.profiles {
			names[i] = profile.Name
		}
		r.wrong(host.Place, "access", "there is no access entry %q%s", host.Access, r.didYouMean(host.Access, names))
		return "", false
	}
	return id, true
}

// defaultAccess is the access entry that an owner gave the environment for its
// new hosts (ADR-128 §7); "" for none. The entry is looked at again here: one with
// a password goes to no host without an owner's word.
func (r *importRun) defaultAccess(environment *domain.Environment) (resource.ID, error) {
	id := resource.ID(environment.AccessProfileID)
	if id == "" {
		return "", nil
	}
	spec, err := defaultAccessSpec(r.ctx, r.host.profiles, r.principal.WorkspaceID, id)
	if errors.Is(err, resource.ErrAccessProfileNotFound) {
		return "", nil
	}
	if err != nil || !spec.MayBeDefault() {
		return "", err
	}
	return id, nil
}

func (r *importRun) accessName(id resource.ID) string {
	for _, profile := range r.profiles {
		if profile.ID == id {
			return profile.Name
		}
	}
	return importfile.NoAccess
}

// mayReach checks the address against the rules of the server.
func (r *importRun) mayReach(host importfile.Host, spec resource.HostSpec) bool {
	if err := r.host.checkTarget(r.ctx, r.principal.WorkspaceID, spec); err != nil {
		r.wrong(host.Place, "address", "%s", importfile.Plain(err))
		return false
	}
	return true
}

// mayTrust checks the right to say which SSH key a host has: a wrong one hands
// the credential of an owner to another machine.
func (r *importRun) mayTrust(host importfile.Host) bool {
	if ownsAccess(r.principal) {
		return true
	}
	r.wrong(host.Place, "hostKey", "only an owner can say which SSH key a host has; without  hostKey  the key waits for an owner's yes")
	return false
}

// nameIsFree says so when a host of another environment has the name.
func (r *importRun) nameIsFree(host importfile.Host) (bool, error) {
	other, err := r.hostNamed(0, host.Name)
	if err != nil || other == nil {
		return err == nil, err
	}
	for _, environment := range r.envs {
		if environment.ID == other.Metadata.EnvironmentID {
			r.wrong(host.Place, "name", "there is a host with this name in %s; move it with  machinarchy hosts move, or use another name", environment.Name)
			return false, nil
		}
	}
	r.wrong(host.Place, "name", "this name is taken; use another")
	return false, nil
}

func (r *importRun) newHost(host importfile.Host, environment *domain.Environment) error {
	if !r.inEnv(host.Place, environment, domain.PermissionInventoryWrite) {
		return nil
	}
	access, ok := r.accessOf(host, "")
	if !ok || host.Address == "" {
		return nil
	}
	said := ""
	if host.Access == "" {
		var err error
		if access, err = r.defaultAccess(environment); err != nil {
			return err
		}
		said = ", the default of " + environment.Name
	}
	spec := resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: access, AccessTarget: resource.HostAccessTarget{Endpoint: host.Address}}
	line := ImportLine{Action: ImportNew, Kind: ImportHost, Name: host.Name, Env: environment.Name, What: []string{host.Address}}
	if access != "" {
		line.What = append(line.What, "access "+r.accessName(access)+said)
	}
	if host.HostKey != "" {
		if !r.mayTrust(host) {
			return nil
		}
		spec.AccessTarget.Trust = []string{host.HostKey}
	}
	created, err := resource.NewHost(r.principal.WorkspaceID, environment.ID, host.Name, host.Tags, spec, r.now)
	if err != nil {
		return r.refuse(host.Place, "", err)
	}
	if !r.mayReach(host, spec) {
		return nil
	}
	if free, err := r.nameIsFree(host); err != nil || !free {
		return err
	}
	if err := r.host.hosts.CreateHost(r.ctx, created); err != nil {
		return err
	}
	r.join(ImportHost, string(created.Metadata.ID), slices.Sorted(maps.Keys(host.Tags)))
	r.hosts = append(r.hosts, importedHost{after: created})
	r.line(line)
	return nil
}

func (r *importRun) changeHost(host importfile.Host, environment *domain.Environment, current *resource.Host) error {
	line := ImportLine{Kind: ImportHost, Name: current.Metadata.Name, Env: environment.Name, base: fmt.Sprint(current.Metadata.ID, current.Metadata.Generation, current.Metadata.Labels)}
	labels := maps.Clone(current.Metadata.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	mine := r.held[thingKey{ImportHost, string(current.Metadata.ID)}].Tags
	var brought []string
	for _, key := range slices.Sorted(maps.Keys(host.Tags)) {
		if value, there := labels[key]; !there || value != host.Tags[key] || slices.Contains(mine, key) {
			brought = append(brought, key)
		}
	}
	taken, ok, err := r.belongs(host.Place, ImportHost, string(current.Metadata.ID), brought, r.principal.AllowsIn(domain.PermissionInventoryWrite, environment.ID))
	if err != nil || !ok {
		return err
	}
	spec, before := current.Spec, current.Spec
	spec.AccessTarget.Trust = slices.Clone(before.AccessTarget.Trust)
	if host.Address != "" && host.Address != before.AccessTarget.Endpoint {
		spec.AccessTarget.Endpoint = host.Address
		// Keys trusted for one address say nothing about another.
		spec.AccessTarget.Trust = nil
		line.What = append(line.What, "address "+host.Address)
	}
	access, ok := r.accessOf(host, before.AccessProfileID)
	if !ok {
		return nil
	}
	if access != before.AccessProfileID {
		spec.AccessProfileID, spec.ProfileRevision = access, 0
		line.What = append(line.What, "access "+r.accessName(access))
	}
	if host.HostKey != "" && !slices.Contains(spec.AccessTarget.Trust, host.HostKey) {
		if !r.mayTrust(host) {
			return nil
		}
		spec.AccessTarget.Trust = []string{host.HostKey}
		line.What = append(line.What, "host key "+host.HostKey)
	}
	line.What = append(line.What, changeTags(labels, host.Tags, mine)...)
	if len(line.What) == 0 {
		r.hosts = append(r.hosts, importedHost{before: current, after: current})
		r.unchanged(line, taken)
		return nil
	}
	if !r.inEnv(host.Place, environment, domain.PermissionInventoryWrite) {
		return nil
	}
	if spec.AccessProfileID != "" && credentialBindingChanged(before, spec) && !ownsAccess(r.principal) {
		r.wrong(host.Place, "address", "only an owner can change the address or the host key of a host that has an access entry, because its credential then goes to another place")
		return nil
	}
	if stored, err := r.storeHost(host, environment, current, labels, spec); err != nil || !stored {
		return err
	}
	line.Action = ImportChanged
	line.What = append(line.What, taken...)
	updated, err := r.host.hosts.GetHost(r.ctx, r.principal.WorkspaceID, current.Metadata.ID)
	if err != nil {
		return err
	}
	r.hosts = append(r.hosts, importedHost{before: current, after: updated})
	r.line(line)
	return nil
}

// changeTags puts the tags of the file into labels and says what changed. Only
// what an earlier number of this import brought (mine) goes away with its line.
func changeTags(labels, wanted map[string]string, mine []string) (what []string) {
	for _, key := range mine {
		_, there := labels[key]
		if _, stays := wanted[key]; there && !stays {
			delete(labels, key)
			what = append(what, "without tag "+key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(wanted)) {
		if value, there := labels[key]; !there || value != wanted[key] {
			labels[key] = wanted[key]
			what = append(what, "tag "+key+"="+wanted[key])
		}
	}
	return what
}

// storeHost writes the tags and the way to a host. stored is false after a
// mistake.
func (r *importRun) storeHost(host importfile.Host, environment *domain.Environment, current *resource.Host, labels map[string]string, spec resource.HostSpec) (stored bool, err error) {
	revision := current.Metadata.Revision
	if !maps.Equal(labels, current.Metadata.Labels) {
		next := *current
		if err := next.UpdateMetadata(revision, next.Metadata.Name, environment.ID, labels, r.now); err != nil {
			return false, r.refuse(host.Place, "tags", err)
		}
		if err := r.host.hosts.UpdateHostMetadata(r.ctx, resource.UpdateHostMetadataCommand{WorkspaceID: r.principal.WorkspaceID, ID: current.Metadata.ID,
			ExpectedRevision: revision, Name: current.Metadata.Name, EnvironmentID: environment.ID, Labels: labels, Now: r.now}); err != nil {
			return false, err
		}
		revision++
	}
	if credentialBindingChanged(current.Spec, spec) {
		if err := spec.Validate(); err != nil {
			return false, r.refuse(host.Place, "", err)
		}
		if !r.mayReach(host, spec) {
			return false, nil
		}
		if err := r.host.hosts.UpdateHostSpec(r.ctx, resource.UpdateHostSpecCommand{WorkspaceID: r.principal.WorkspaceID, ID: current.Metadata.ID,
			ExpectedRevision: revision, ExpectedGeneration: current.Metadata.Generation, Spec: spec, Now: r.now}); err != nil {
			return false, err
		}
	}
	return true, nil
}
