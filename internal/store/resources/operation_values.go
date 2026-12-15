package resources

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func sameOperationSpec(a, b resource.OperationSpec) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && string(x) == string(y)
}

func nullableInt(result *resource.TargetResult, value func(*resource.TargetResult) *int) any {
	if result == nil || value(result) == nil {
		return nil
	}
	return *value(result)
}

func (s *Store) encryptTargetOutput(ctx context.Context, workspaceID domain.WorkspaceID, operationID, hostID resource.ID, result *resource.TargetResult) (string, error) {
	if result == nil || (result.Output == "" && result.Stdout == "" && result.Stderr == "") {
		return "", nil
	}
	value := result.Output
	if result.Stdout != "" || result.Stderr != "" {
		data, err := json.Marshal(storedStreams{Stdout: result.Stdout, Stderr: result.Stderr,
			StdoutBytes: result.StdoutBytes, StderrBytes: result.StderrBytes, Truncated: result.Truncated})
		if err != nil {
			return "", fmt.Errorf("encode Operation output streams: %w", err)
		}
		value = string(data)
	}
	return s.cipher.Seal(ctx, []byte(value), dataAAD(columnOutput, workspaceID, string(operationID), string(hostID)))
}

// storedStreams is the encrypted form of a target's output streams.
type storedStreams struct {
	Stdout      string `json:"stdout"`
	Stderr      string `json:"stderr"`
	StdoutBytes int64  `json:"stdoutBytes,omitempty"`
	StderrBytes int64  `json:"stderrBytes,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}

func targetErrorClass(result *resource.TargetResult) string {
	if result == nil {
		return ""
	}
	return string(result.ErrorClass)
}

func nullablePositiveID(value int) any {
	if value <= 0 {
		return nil
	}
	return value
}
