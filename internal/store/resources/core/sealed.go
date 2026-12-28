package core

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/pkg/crypto"
)

// Operation data at rest (AUDIT S-07, Phase 16). Specs, per-host output and
// live progress are sealed like Secret Store values: a fresh data key per
// value, wrapped by the key provider under a named key, and AAD that binds
// the ciphertext to its column, workspace, Operation and host, so a value
// cannot be moved to another row.
//
// Stored form (field order fixed by the struct, which the rewrap's prefix
// match relies on):
//
//	{"v":2,"k":"local:bootstrap-v1","w":"<wrapped data key>","c":"<value>"}
//
// Any other form is refused. Builds from before the first release stored
// ciphertext with no key ID or AAD, which could be moved between rows; no
// released build wrote it.

const SealedPrefix = `{"v":2,"k":`

type sealedValue struct {
	Version int    `json:"v"`
	KeyID   string `json:"k"`
	Wrapped []byte `json:"w"`
	Value   []byte `json:"c"`
}

// ErrUnsealedData marks a stored value that is not in the sealed form. It is
// never decrypted: nothing binds it to its row.
var ErrUnsealedData = errors.New("operation data is not sealed for its row and is not accepted")

// DataCipher seals Operation data.
type DataCipher struct {
	keys   secrets.KeyProvider
	random io.Reader
}

// NewDataCipher seals and opens values with keys.
func NewDataCipher(keys secrets.KeyProvider) (*DataCipher, error) {
	if keys == nil {
		return nil, errors.New("operation data cipher requires a key provider")
	}
	return &DataCipher{keys: keys, random: rand.Reader}, nil
}

// Column names bound into the AAD.
const (
	ColumnSpec   = "spec"
	ColumnOutput = "output"
	ColumnLive   = "live"
	// ColumnRequest is the submit request an idempotency key stands for.
	ColumnRequest = "request"
	// ColumnSchedule is a schedule's definition.
	ColumnSchedule = "schedule"
	// ColumnWorkflow is the document of a workflow version.
	ColumnWorkflow = "workflow"
	// ColumnRunTemplate is the definition of a run template revision.
	ColumnRunTemplate = "run-template"
	// ColumnSecondFactor is the key of an account's second factor, and
	// ColumnSecondFactorSetup one that waits for its first code. The account's
	// ID takes the place of the Operation's.
	ColumnSecondFactor      = "second-factor"
	ColumnSecondFactorSetup = "second-factor-setup"
	// ColumnImport is the file of an import with its list.
	ColumnImport = "import"
	// ColumnConfiguration is the document of a Configuration revision.
	ColumnConfiguration = "configuration"
	// ColumnCatalog is a signed catalog, which holds the items of a revision.
	ColumnCatalog = "config-catalog"
	// ColumnAgentInput is what a command without an Operation carries.
	ColumnAgentInput = "agent-input"
)

// DataAAD binds a value to where it is stored.
func DataAAD(column string, workspaceID domain.WorkspaceID, operationID, hostID string) string {
	return fmt.Sprintf("machinarchy/operation-data/v2/%s/%d/%s/%s", column, workspaceID, operationID, hostID)
}

// Seal encrypts plain for the given place.
func (c *DataCipher) Seal(ctx context.Context, plain []byte, aad string) (string, error) {
	keyID, err := c.keys.CurrentKeyID(ctx)
	if err != nil {
		return "", fmt.Errorf("operation data key: %w", err)
	}
	dek := make([]byte, 32)
	if _, err := io.ReadFull(c.random, dek); err != nil {
		return "", err
	}
	defer Wipe(dek)
	value, err := crypto.EncryptBytes(plain, dek, []byte("value:"+aad))
	if err != nil {
		return "", err
	}
	wrapped, err := c.keys.Wrap(ctx, keyID, dek, []byte("dek:"+aad+"/"+keyID))
	if err != nil {
		return "", fmt.Errorf("wrap operation data key: %w", err)
	}
	encoded, err := json.Marshal(sealedValue{Version: 2, KeyID: keyID, Wrapped: wrapped, Value: value})
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// Open decrypts a value sealed for the given place.
func (c *DataCipher) Open(ctx context.Context, text, aad string) ([]byte, error) {
	if !strings.HasPrefix(text, SealedPrefix) {
		return nil, ErrUnsealedData
	}
	var sealed sealedValue
	if err := json.Unmarshal([]byte(text), &sealed); err != nil || sealed.Version != 2 || sealed.KeyID == "" {
		return nil, errors.New("operation data is malformed")
	}
	dek, err := c.keys.Unwrap(ctx, sealed.KeyID, sealed.Wrapped, []byte("dek:"+aad+"/"+sealed.KeyID))
	if err != nil {
		return nil, fmt.Errorf("unwrap operation data key %s: %w", sealed.KeyID, err)
	}
	defer Wipe(dek)
	plain, err := crypto.DecryptBytes(sealed.Value, dek, []byte("value:"+aad))
	if err != nil {
		return nil, errors.New("operation data does not open for this row")
	}
	return plain, nil
}

// Rewrap returns text with its data key wrapped under the current key, the
// value unchanged. It reports false when text is already under the current key.
func (c *DataCipher) Rewrap(ctx context.Context, text, aad string) (string, bool, error) {
	current, err := c.keys.CurrentKeyID(ctx)
	if err != nil {
		return "", false, err
	}
	if !strings.HasPrefix(text, SealedPrefix) {
		return "", false, ErrUnsealedData
	}
	var sealed sealedValue
	if err := json.Unmarshal([]byte(text), &sealed); err != nil || sealed.Version != 2 {
		return "", false, errors.New("operation data is malformed")
	}
	if sealed.KeyID == current {
		return text, false, nil
	}
	dek, err := c.keys.Unwrap(ctx, sealed.KeyID, sealed.Wrapped, []byte("dek:"+aad+"/"+sealed.KeyID))
	if err != nil {
		return "", false, fmt.Errorf("unwrap operation data key %s: %w", sealed.KeyID, err)
	}
	defer Wipe(dek)
	if sealed.Wrapped, err = c.keys.Wrap(ctx, current, dek, []byte("dek:"+aad+"/"+current)); err != nil {
		return "", false, err
	}
	sealed.KeyID = current
	encoded, err := json.Marshal(sealed)
	return string(encoded), err == nil, err
}

// KeyPrefixes are the stored prefixes of values under keyID, in every
// spelling of it (bare local IDs are never used for Operation data, but the
// canonical and bare forms are both matched).
func KeyPrefixes(keyID string) ([]string, error) {
	ids := []string{keyID}
	if bare, ok := strings.CutPrefix(keyID, secrets.LocalKeyIDPrefix); ok {
		ids = append(ids, bare)
	} else if !strings.Contains(keyID, ":") {
		ids = append(ids, secrets.LocalKeyIDPrefix+keyID)
	}
	prefixes := make([]string, len(ids))
	for i, id := range ids {
		// The same encoder Seal uses (it escapes <, > and &), so the prefix
		// matches the stored text exactly.
		encoded, err := json.Marshal(id)
		if err != nil {
			return nil, err
		}
		prefixes[i] = SealedPrefix + string(encoded) + ","
	}
	return prefixes, nil
}

func Wipe(value []byte) {
	for i := range value {
		value[i] = 0
	}
}
