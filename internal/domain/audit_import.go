package domain

import "context"

type auditImportKey struct{}

type auditImport struct {
	name   string
	number uint64
}

// WithAuditImport makes every audit event that is written with the context name
// the import, and the number of it, that changed the thing (ADR-128 §7).
func WithAuditImport(ctx context.Context, name string, number uint64) context.Context {
	return context.WithValue(ctx, auditImportKey{}, auditImport{name, number})
}

// AuditImport is the import of WithAuditImport; "" for none.
func AuditImport(ctx context.Context) (name string, number uint64) {
	found, _ := ctx.Value(auditImportKey{}).(auditImport)
	return found.name, found.number
}
