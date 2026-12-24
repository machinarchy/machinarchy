package grpc

import (
	"context"
	"fmt"
	"path"
	"runtime"
	"runtime/debug"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// A panic in a handler (a bug in the service or a library) would end the
// process, and with it every other agent's stream. gRPC does not recover from
// it, so the service does: the call fails and the others carry on.

// errPanicked is all the caller learns. Agents try again on this code.
var errPanicked = status.Error(codes.Internal, "internal error")

func newPanics(registerer prometheus.Registerer) *prometheus.CounterVec {
	return registerCounter(registerer, "grpc_panics_total", "Agent gRPC calls that ended with a panic.", "method")
}

func (s *Server) isolateUnary(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (out any, err error) {
	defer s.isolatePanic(path.Base(info.FullMethod), &err)
	return handler(ctx, req)
}

func (s *Server) isolateStream(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
	defer s.isolatePanic(path.Base(info.FullMethod), &err)
	return handler(srv, stream)
}

// receive reads one message of a Commands stream. Streams are read in
// goroutines of their own, where the interceptor does not see a panic.
func (s *Server) receive(stream grpc.ServerStream, in *frame) (err error) {
	defer s.isolatePanic("Commands", &err)
	return stream.RecvMsg(in)
}

// isolatePanic is deferred around a call and turns its panic into errPanicked.
// method is one of the registered methods. The value of a panic can quote the
// message, so only its type is logged, except for the runtime's own errors.
func (s *Server) isolatePanic(method string, err *error) {
	recovered := recover()
	if recovered == nil {
		return
	}
	cause := fmt.Sprintf("%T", recovered)
	if own, ok := recovered.(runtime.Error); ok {
		cause = own.Error()
	}
	s.panics.WithLabelValues(method).Inc()
	s.logger.Error("agent call panicked", "method", method, "panic", cause, "stack", string(debug.Stack()))
	*err = errPanicked
}
