package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// The types below mirror the JSON of /api/v1/managed. The CLI keeps its own
// copies (ADR-035: it may only depend on the public HTTP API).

// Host is a managed host. It never contains credentials: authentication is
// behind the Access Profile it references.
type Host struct {
	Metadata HostMetadata `json:"metadata" yaml:"metadata"`
	Spec     HostSpec     `json:"spec" yaml:"spec"`
	Status   HostStatus   `json:"status" yaml:"status"`
	// Facts comes only with a single host read; nil means none are stored.
	Facts *HostFacts `json:"facts,omitempty" yaml:"facts,omitempty"`
}

// HostFacts is what a host last reported about itself.
type HostFacts struct {
	CollectedAt  time.Time     `json:"collectedAt" yaml:"collectedAt"`
	OSPlatform   string        `json:"osPlatform" yaml:"osPlatform"`
	OSName       string        `json:"osName,omitempty" yaml:"osName,omitempty"`
	OSVersion    string        `json:"osVersion,omitempty" yaml:"osVersion,omitempty"`
	Kernel       string        `json:"kernel,omitempty" yaml:"kernel,omitempty"`
	Architecture string        `json:"architecture" yaml:"architecture"`
	LogicalCPUs  int           `json:"logicalCpus" yaml:"logicalCpus"`
	Memory       *HostCapacity `json:"memory,omitempty" yaml:"memory,omitempty"`
	RootFS       *HostCapacity `json:"rootFs,omitempty" yaml:"rootFs,omitempty"`
	Disks        []HostDisk    `json:"disks,omitempty" yaml:"disks,omitempty"`
	Interfaces   []HostNIC     `json:"interfaces,omitempty" yaml:"interfaces,omitempty"`
	// Custom are the operator's static facts; CustomTruncated reports that
	// some were left out.
	Custom          map[string]string `json:"custom,omitempty" yaml:"custom,omitempty"`
	CustomTruncated bool              `json:"customTruncated,omitempty" yaml:"customTruncated,omitempty"`
}

// HostDisk is one mounted filesystem.
type HostDisk struct {
	Mount          string `json:"mount" yaml:"mount"`
	Device         string `json:"device,omitempty" yaml:"device,omitempty"`
	Filesystem     string `json:"filesystem,omitempty" yaml:"filesystem,omitempty"`
	TotalBytes     uint64 `json:"totalBytes" yaml:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes" yaml:"availableBytes"`
}

// HostNIC is one network interface.
type HostNIC struct {
	Name      string   `json:"name" yaml:"name"`
	MAC       string   `json:"mac,omitempty" yaml:"mac,omitempty"`
	Up        bool     `json:"up" yaml:"up"`
	Addresses []string `json:"addresses,omitempty" yaml:"addresses,omitempty"`
}

// HostCapacity is a total and available number of bytes.
type HostCapacity struct {
	TotalBytes     uint64 `json:"totalBytes" yaml:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes" yaml:"availableBytes"`
}

type HostMetadata struct {
	ID            string            `json:"id" yaml:"id"`
	EnvironmentID int               `json:"environmentId,omitempty" yaml:"environmentId,omitempty"`
	Name          string            `json:"name" yaml:"name"`
	Labels        map[string]string `json:"labels,omitempty" yaml:"labels,omitempty"`
	Generation    uint64            `json:"generation" yaml:"generation"`
	Revision      uint64            `json:"revision" yaml:"revision"`
	CreatedAt     time.Time         `json:"createdAt" yaml:"createdAt"`
	UpdatedAt     time.Time         `json:"updatedAt" yaml:"updatedAt"`
}

type HostSpec struct {
	Presence        string           `json:"presence,omitempty" yaml:"presence,omitempty"`
	AccessProfileID string           `json:"accessProfileId,omitempty" yaml:"accessProfileId,omitempty"`
	AccessTarget    HostAccessTarget `json:"accessTarget,omitempty" yaml:"accessTarget,omitempty"`
}

type HostAccessTarget struct {
	Endpoint string   `json:"endpoint,omitempty" yaml:"endpoint,omitempty"`
	Trust    []string `json:"trust,omitempty" yaml:"trust,omitempty"`
}

type HostStatus struct {
	// ObservedGeneration is the newest generation a check has reported on.
	ObservedGeneration uint64            `json:"observedGeneration" yaml:"observedGeneration"`
	Phase              string            `json:"phase" yaml:"phase"`
	Conditions         []Condition       `json:"conditions,omitempty" yaml:"conditions,omitempty"`
	ObservedHostKeys   []ObservedHostKey `json:"observedHostKeys,omitempty" yaml:"observedHostKeys,omitempty"`
	// LastObservedAt is when a check last reported; nil means never.
	LastObservedAt *time.Time `json:"lastObservedAt,omitempty" yaml:"lastObservedAt,omitempty"`
}

// ObservedHostKey is an SSH host key the controller saw on the network.
type ObservedHostKey struct {
	Algorithm   string    `json:"algorithm" yaml:"algorithm"`
	Fingerprint string    `json:"fingerprint" yaml:"fingerprint"`
	FirstSeenAt time.Time `json:"firstSeenAt" yaml:"firstSeenAt"`
	LastSeenAt  time.Time `json:"lastSeenAt,omitempty" yaml:"lastSeenAt,omitempty"`
}

type Condition struct {
	Type    string `json:"type" yaml:"type"`
	Status  string `json:"status" yaml:"status"`
	Reason  string `json:"reason" yaml:"reason"`
	Message string `json:"message,omitempty" yaml:"message,omitempty"`
	// Explanation says what Reason means; nil from a server that does not say.
	Explanation *CodeExplanation `json:"explanation,omitempty" yaml:"explanation,omitempty"`
}

// CodeExplanation is what the server says about an error code or a host reason.
type CodeExplanation struct {
	Summary string `json:"summary" yaml:"summary"`
	// Ran is yes, no or unknown; empty for a host.
	Ran     string `json:"ran,omitempty" yaml:"ran,omitempty"`
	Why     string `json:"why" yaml:"why"`
	Next    string `json:"next" yaml:"next"`
	Command string `json:"command,omitempty" yaml:"command,omitempty"`
}

// AccessProfile is a credential profile; Credential is a reference only.
type AccessProfile struct {
	ID              string `json:"id" yaml:"id"`
	Name            string `json:"name" yaml:"name"`
	Description     string `json:"description,omitempty" yaml:"description,omitempty"`
	CurrentRevision uint64 `json:"currentRevision" yaml:"currentRevision"`
	// PublicKey and Fingerprint are set when the server generated the key (ADR-108).
	PublicKey   string `json:"publicKey,omitempty" yaml:"publicKey,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty" yaml:"fingerprint,omitempty"`
}

// TargetRule selects hosts: a selector, include/exclude lists, groups, or all.
type TargetRule struct {
	Selector string   `json:"selector,omitempty" yaml:"selector,omitempty"`
	Include  []string `json:"include,omitempty" yaml:"include,omitempty"`
	Exclude  []string `json:"exclude,omitempty" yaml:"exclude,omitempty"`
	All      bool     `json:"all,omitempty" yaml:"all,omitempty"`
	// Groups are Host Group names or IDs (ADR-071). A server that predates them
	// ignores the field, so a client must require TargetSet.Groups to echo it.
	Groups []string `json:"groups,omitempty" yaml:"groups,omitempty"`
}

// TargetSet is a preview of the hosts a rule selects.
type TargetSet struct {
	Hosts           []Host   `json:"hosts" yaml:"hosts"`
	Excluded        []Host   `json:"excluded" yaml:"excluded"`
	UnknownIncludes []string `json:"unknownIncludes" yaml:"unknownIncludes"`
	UnknownExcludes []string `json:"unknownExcludes" yaml:"unknownExcludes"`
	TargetsHash     string   `json:"targetsHash" yaml:"targetsHash"`
	// Groups echoes the rule's groups.
	Groups []string `json:"groups,omitempty" yaml:"groups,omitempty"`
	// LeftOut are the hosts the rule selects that the task cannot run on.
	LeftOut []LeftOutHost `json:"leftOut,omitempty" yaml:"leftOut,omitempty"`
}

// LeftOutHost is a host a run does not take, and why.
type LeftOutHost struct {
	HostID      string `json:"hostId" yaml:"hostId"`
	DisplayName string `json:"displayName" yaml:"displayName"`
	Reason      string `json:"reason" yaml:"reason"`
}

// Page is one page of a list response.
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}

// HostQuery filters GET /managed/hosts.
type HostQuery struct {
	Selector      string
	EnvironmentID int
	// Group is one Host Group. A server that predates groups ignores it: read
	// the group first.
	Group string
	// Phase is Pending, Active or Deleting; empty means any.
	Phase  string
	Cursor string
	// Limit is the page size (server maximum 500); 0 uses the server default.
	Limit int
}

func managedPath(segments ...string) string {
	path := "/api/v1/managed"
	for _, segment := range segments {
		path += "/" + url.PathEscape(segment)
	}
	return path
}

func withQuery(path string, values url.Values) string {
	if encoded := values.Encode(); encoded != "" {
		return path + "?" + encoded
	}
	return path
}

func (c *HTTPClient) ListHosts(ctx context.Context, query HostQuery) (Page[Host], error) {
	values := url.Values{}
	if query.Selector != "" {
		values.Set("selector", query.Selector)
	}
	if query.Group != "" {
		values.Set("group", query.Group)
	}
	if query.EnvironmentID > 0 {
		values.Set("environment", strconv.Itoa(query.EnvironmentID))
	}
	if query.Phase != "" {
		values.Set("phase", query.Phase)
	}
	if query.Cursor != "" {
		values.Set("cursor", query.Cursor)
	}
	if query.Limit > 0 {
		values.Set("limit", strconv.Itoa(query.Limit))
	}
	var page Page[Host]
	err := c.get(ctx, withQuery(managedPath("hosts"), values), &page)
	return page, err
}

func (c *HTTPClient) GetHost(ctx context.Context, id string) (*Host, error) {
	var host Host
	if err := c.get(ctx, managedPath("hosts", id), &host); err != nil {
		return nil, err
	}
	return &host, nil
}

// HostPackages is the package inventory a host last reported.
type HostPackages struct {
	CollectedAt time.Time `json:"collectedAt" yaml:"collectedAt"`
	Manager     string    `json:"manager" yaml:"manager"`
	// Truncated reports that at least one installed package was left out.
	Truncated bool          `json:"truncated" yaml:"truncated"`
	Packages  []HostPackage `json:"packages" yaml:"packages"`
}

// HostPackage is one installed package.
type HostPackage struct {
	Name         string `json:"name" yaml:"name"`
	Version      string `json:"version" yaml:"version"`
	Architecture string `json:"architecture,omitempty" yaml:"architecture,omitempty"`
}

func (c *HTTPClient) GetHostPackages(ctx context.Context, id string) (*HostPackages, error) {
	var response struct {
		Inventory *HostPackages `json:"inventory"`
	}
	if err := c.get(ctx, managedPath("hosts", id, "packages"), &response); err != nil {
		return nil, err
	}
	return response.Inventory, nil
}

// HostInput creates a managed host.
type HostInput struct {
	// EnvironmentID places the host; 0 lets the server use its default env.
	EnvironmentID int               `json:"environmentId,omitempty"`
	Name          string            `json:"name"`
	Labels        map[string]string `json:"labels,omitempty"`
	Spec          HostSpec          `json:"spec"`
}

func (c *HTTPClient) CreateHost(ctx context.Context, input HostInput) (*Host, error) {
	var host Host
	if err := c.request(ctx, http.MethodPost, managedPath("hosts"), input, &host); err != nil {
		return nil, err
	}
	return &host, nil
}

// MaxHostBatch is the server's limit of hosts in one batch request.
const MaxHostBatch = 100

// HostBatchOutcome is the server's result for one host of a batch.
type HostBatchOutcome struct {
	Index  int    `json:"index" yaml:"index"`
	Name   string `json:"name" yaml:"name"`
	Status string `json:"status" yaml:"status"`
	ID     string `json:"id,omitempty" yaml:"id,omitempty"`
	Error  string `json:"error,omitempty" yaml:"error,omitempty"`
}

// HostBatchResult is the per-host report of CreateHostsBatch.
type HostBatchResult struct {
	ValidateOnly bool               `json:"validateOnly" yaml:"validateOnly"`
	Created      int                `json:"created" yaml:"created"`
	Failed       int                `json:"failed" yaml:"failed"`
	Results      []HostBatchOutcome `json:"results" yaml:"results"`
}

// CreateHostsBatch registers up to MaxHostBatch hosts in one request. Items
// are independent and create-only; with validateOnly nothing is written.
func (c *HTTPClient) CreateHostsBatch(ctx context.Context, hosts []HostInput, validateOnly bool) (*HostBatchResult, error) {
	body := struct {
		ValidateOnly bool        `json:"validateOnly,omitempty"`
		Hosts        []HostInput `json:"hosts"`
	}{validateOnly, hosts}
	var result HostBatchResult
	if err := c.request(ctx, http.MethodPost, managedPath("hosts", "batch"), body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *HTTPClient) DeleteHost(ctx context.Context, id string, revision uint64) error {
	values := url.Values{"revision": {strconv.FormatUint(revision, 10)}}
	if confirmed := c.confirmedEnvs(); len(confirmed) > 0 {
		values["confirmEnvironment"] = confirmed
	}
	return c.request(ctx, http.MethodDelete, withQuery(managedPath("hosts", id), values), nil, nil)
}

// MoveHost sends the host's current spec back with a new environment. A
// server that predates host environments ignores the field and answers 204 as
// for any update, so the caller re-reads the host to see whether it moved.
func (c *HTTPClient) MoveHost(ctx context.Context, id string, revision, generation uint64, spec HostSpec, environmentID int) error {
	body := map[string]any{"revision": revision, "generation": generation, "spec": spec, "environmentId": environmentID}
	if confirmed := c.confirmedEnvs(); len(confirmed) > 0 {
		body["confirmEnvironment"] = confirmed
	}
	return c.request(ctx, http.MethodPut, managedPath("hosts", id), body, nil)
}

func (c *HTTPClient) SetHostLabels(ctx context.Context, id string, revision uint64, labels map[string]string) (*Host, error) {
	var host Host
	err := c.request(ctx, http.MethodPatch, managedPath("hosts", id, "labels"),
		map[string]any{"revision": revision, "labels": labels}, &host)
	if err != nil {
		return nil, err
	}
	return &host, nil
}

// TrustHostKeys approves the given host key fingerprints for a Host whose
// spec generation is still the one the caller reviewed.
func (c *HTTPClient) TrustHostKeys(ctx context.Context, id string, generation uint64, fingerprints []string, replace bool) (*Host, error) {
	var host Host
	body := map[string]any{"generation": generation, "fingerprints": fingerprints, "replace": replace}
	if confirmed := c.confirmedEnvs(); len(confirmed) > 0 {
		body["confirmEnvironment"] = confirmed
	}
	err := c.request(ctx, http.MethodPost, managedPath("hosts", id, "trust"), body, &host)
	if err != nil {
		return nil, err
	}
	return &host, nil
}

// TrustAgentIdentity implements InventoryClient.
func (c *HTTPClient) TrustAgentIdentity(ctx context.Context, hostID, agentID, address string, expectedRevision uint64) error {
	body := map[string]any{"expectedRevision": expectedRevision, "agentId": agentID, "expectedAddress": address}
	if confirmed := c.confirmedEnvs(); len(confirmed) > 0 {
		body["confirmEnvironment"] = confirmed
	}
	return c.request(ctx, http.MethodPost, managedPath("hosts", hostID, "trust-agent"), body, nil)
}

// CheckStep is one step of a host check: ok, failed or notChecked.
type CheckStep struct {
	Name   string `json:"name" yaml:"name"`
	State  string `json:"state" yaml:"state"`
	Reason string `json:"reason,omitempty" yaml:"reason,omitempty"`
	// LastKnownAt is set when the server did not look now.
	LastKnownAt *time.Time       `json:"lastKnownAt,omitempty" yaml:"lastKnownAt,omitempty"`
	Explanation *CodeExplanation `json:"explanation,omitempty" yaml:"explanation,omitempty"`
}

// HostCheck is the server's answer to an on-demand SSH check of a host.
type HostCheck struct {
	HostID    string    `json:"hostId" yaml:"hostId"`
	Ready     bool      `json:"ready" yaml:"ready"`
	Reachable bool      `json:"reachable" yaml:"reachable"`
	Reason    string    `json:"reason" yaml:"reason"`
	Message   string    `json:"message,omitempty" yaml:"message,omitempty"`
	CheckedAt time.Time `json:"checkedAt" yaml:"checkedAt"`
	// Explanation says what Reason means; nil for a ready host.
	Explanation *CodeExplanation `json:"explanation,omitempty" yaml:"explanation,omitempty"`
	// Steps is empty for an agent host and from an older server.
	Steps []CheckStep `json:"steps,omitempty" yaml:"steps,omitempty"`
}

// CheckHost asks the server to verify a host's SSH access now. It trusts
// nothing and changes nothing.
func (c *HTTPClient) CheckHost(ctx context.Context, id string) (*HostCheck, error) {
	var check HostCheck
	if err := c.request(ctx, http.MethodPost, managedPath("hosts", id, "check"), nil, &check); err != nil {
		return nil, err
	}
	return &check, nil
}

func (c *HTTPClient) ListAccessProfiles(ctx context.Context, cursor string) (Page[AccessProfile], error) {
	var page Page[AccessProfile]
	values := url.Values{}
	if cursor != "" {
		values.Set("cursor", cursor)
	}
	err := c.get(ctx, withQuery(managedPath("access-profiles"), values), &page)
	return page, err
}
