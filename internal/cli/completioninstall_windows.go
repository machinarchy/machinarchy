package cli

// ownFolder is false on Windows: who owns a folder is not asked there, so the
// folder below the home folder is used.
func ownFolder(string) bool { return false }
