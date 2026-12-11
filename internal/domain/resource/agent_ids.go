package resource

import (
	"crypto/rand"
	"encoding/hex"
)

// NewAgentCommandID returns a command ID for the agent protocol.
func NewAgentCommandID() (string, error) { return randomAgentID("cmd-") }

// NewAgentOperationID returns the agent's ID for one target's call.
func NewAgentOperationID() (string, error) { return randomAgentID("op-") }

func randomAgentID(prefix string) (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw), nil
}
