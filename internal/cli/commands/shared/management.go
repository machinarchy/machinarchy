package shared

// SecretMetadata is what the CLI shows of a secret; values are never returned.
type SecretMetadata struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Purpose        string `json:"purpose"`
	CurrentVersion uint64 `json:"currentVersion"`
	UpdatedAt      string `json:"updatedAt"`
}
