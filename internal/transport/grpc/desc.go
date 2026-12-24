package grpc

import (
	"context"

	"google.golang.org/grpc"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
)

type service interface {
	register(context.Context, *frame) (*frame, error)
	renew(context.Context, *frame) (*frame, error)
	sendResult(context.Context, *frame) (*frame, error)
	secrets(context.Context, *frame) (*frame, error)
	commands(grpc.ServerStream) error
	receiveFirst(grpc.ServerStream, *frame) error
	isolate(method string, handle func() error) error
}

// handled describes a method whose panic ends only its call. It is not left to
// an interceptor: gRPC calls the stream interceptor for real streams only.
func handled(name string, streams bool, handle func(service, grpc.ServerStream) error) grpc.StreamDesc {
	return grpc.StreamDesc{StreamName: name, ServerStreams: streams, ClientStreams: streams,
		Handler: func(srv any, stream grpc.ServerStream) error {
			s := srv.(service)
			return s.isolate(name, func() error { return handle(s, stream) })
		}}
}

// unary describes a unary method as a stream of one message each way, which is
// the same on the wire. gRPC reads the message of a unary method before it asks
// the service; this way the call first waits for its turn to be read.
func unary(name string, call func(service, context.Context, *frame) (*frame, error)) grpc.StreamDesc {
	return handled(name, false, func(s service, stream grpc.ServerStream) error {
		var in frame
		if err := s.receiveFirst(stream, &in); err != nil {
			return err
		}
		out, err := call(s, stream.Context(), &in)
		if err != nil {
			return err
		}
		return stream.SendMsg(out)
	})
}

var serviceDesc = grpc.ServiceDesc{
	ServiceName: ServiceName,
	HandlerType: (*service)(nil),
	Streams: []grpc.StreamDesc{
		unary("Register", service.register),
		unary("Renew", service.renew),
		unary("SendResult", service.sendResult),
		unary(agentv1.MethodSecrets, service.secrets),
		handled("Commands", true, service.commands),
	},
}
