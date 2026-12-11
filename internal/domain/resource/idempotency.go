package resource

import (
	"context"
	"errors"
	"regexp"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// ErrIdempotencyKeyReused reports a key already used by the same user for a
// different request (ADR-072 §1).
var ErrIdempotencyKeyReused = errors.New("the idempotency key was already used for a different request")

var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// ValidIdempotencyKey reports whether key may name a submit request.
func ValidIdempotencyKey(key string) bool { return idempotencyKeyPattern.MatchString(key) }

// IdempotencyRepository finds the Operation a user's key already created in a
// workspace, with the request it was created for. It returns
// ErrOperationNotFound when the key is unused.
type IdempotencyRepository interface {
	FindOperationByKey(ctx context.Context, workspaceID domain.WorkspaceID, userID int, key string) (ID, []byte, error)
}
