// Package agentgateway is the controller side of protocol/agentv1: it enrols
// host agents, renews their leases, sends signed capability commands over
// JetStream and verifies their results (AUDIT/04 M-1 to M-8).
//
// It is deliberately minimal: one shared enrollment token, synchronous
// capability calls, and no Operation integration yet (M-9).
package agentgateway
