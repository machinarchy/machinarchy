package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

// Secret references of Configurations, resolved per Host (ADR-079).

// HostBinding digests what decides where a value sent to a Host ends up: its
// connector, endpoint, trust material and agent binding (ADR-079 §2). revision
// is nil when the Host's profile is gone. Stored acceptances hold this digest:
// changing what it covers asks owners to accept again.
func HostBinding(host *Host, revision *AccessProfileRevision, agentID string, agentEpoch int64) (string, error) {
	material := struct {
		Profile     ID
		Connector   ConnectorKind
		Endpoint    string
		Trust       []string
		HostKeys    HostKeyPolicy
		Authorities []string
		Agent       string
		AgentEpoch  int64
	}{Profile: host.Spec.AccessProfileID, Endpoint: host.Spec.AccessTarget.Endpoint,
		Trust: slices.Sorted(slices.Values(host.Spec.AccessTarget.Trust)), Agent: agentID, AgentEpoch: agentEpoch}
	if revision != nil {
		material.Connector, material.HostKeys = revision.Spec.Connector, revision.Spec.HostKeyPolicy
		material.Authorities = slices.Sorted(slices.Values(revision.Spec.HostCertificateAuthorities))
	}
	encoded, err := json.Marshal(material)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

// TaskSecretRefs returns the secret versions the items refer to, each once in
// item order, and the IDs of the items that refer to one.
func TaskSecretRefs(items []configv1.TaskItem) ([]configv1.SecretRef, map[string]bool, error) {
	var refs []configv1.SecretRef
	backed := map[string]bool{}
	for _, item := range items {
		if item.Type != configv1.TypeFile {
			continue
		}
		spec, err := configv1.ParseFileSpec(item.Spec)
		if err != nil {
			return nil, nil, errors.New("read an item's secret reference")
		}
		if spec.ContentFrom == nil {
			continue
		}
		backed[item.ID] = true
		if ref := spec.ContentFrom.Secret; !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs, backed, nil
}

// SanitizeConfigOutput rewrites the output of a task that was sent secret
// values (ADR-079 §4). Every string the Host returned is masked; an item backed
// by a secret keeps no message and no content values; and no free text is kept
// when a value is too long to mask. Output that is not a task result is an
// error, so that it is never stored.
func SanitizeConfigOutput(output []byte, backed map[string]bool, masker *OutputMasker) ([]byte, error) {
	var result configv1.TaskOutput
	if err := json.Unmarshal(output, &result); err != nil {
		return nil, errors.New("the output is not a configuration task result")
	}
	mask := func(value string) string {
		data := []byte(value)
		masker.Mask(data)
		return string(data)
	}
	for i := range result.Items {
		item := &result.Items[i]
		secret, withheld := backed[item.ID], masker.Withholds()
		item.ID, item.Type, item.Fingerprint = mask(item.ID), mask(item.Type), mask(item.Fingerprint)
		item.Status = configv1.Status(mask(string(item.Status)))
		if item.Error != nil {
			item.Error.Class = configv1.ErrorClass(mask(string(item.Error.Class)))
			if item.Error.Message = mask(item.Error.Message); secret || withheld {
				item.Error.Message = ""
			}
		}
		for j := range item.Changes {
			change := &item.Changes[j]
			change.Property = mask(change.Property)
			change.From, change.To = mask(change.From), mask(change.To)
			if withheld || (secret && change.Property == "content") {
				change.From, change.To = "", ""
			}
		}
	}
	return json.Marshal(result)
}

// SecretResolutionAuditor records that a secret version is about to be sent to
// a Host, without its value (ADR-079 §3). Nothing is sent when it cannot.
type SecretResolutionAuditor interface {
	AuditSecretResolution(ctx context.Context, workspaceID int, secretID string, version int64, hostID, operationID ID) error
}
