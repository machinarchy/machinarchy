package domain

// WorkspaceID identifies a workspace. It is a distinct type so the compiler
// refuses another integer, such as a user ID or a limit, in its place.
type WorkspaceID int

// DefaultWorkspaceID is the single shared workspace (ADR-0003). The schema
// keeps workspace_id columns so multi-tenancy stays possible later.
const DefaultWorkspaceID WorkspaceID = 1
