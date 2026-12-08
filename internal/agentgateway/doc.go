// Package agentgateway is the controller's side of the conversation with host
// agents. It enrols them with one-time tokens, renews their leases, signs the
// commands queued for them and verifies the results they sign. It decides what
// an agent may receive and send; the network front is transport/grpcserver, and
// the order of queued commands comes from a delivery engine.
//
// The message formats are the agentv1 protocol module of machinarchy-agent.
// See ADR-057, ADR-059 and ADR-082.
package agentgateway
