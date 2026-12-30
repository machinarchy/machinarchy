package joinforget

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/testutil/jobtest"
)

type joined struct {
	resource.JoinForgetStore
	during func()
}

func (j joined) ListForgettableHosts(context.Context, resource.ID, int) ([]resource.JoinedHost, error) {
	j.during()
	return nil, nil
}

type noHosts struct{}

func (noHosts) GetHost(context.Context, domain.WorkspaceID, resource.ID) (*resource.Host, error) {
	return nil, resource.ErrHostNotFound
}

func (noHosts) DeleteHost(context.Context, domain.WorkspaceID, resource.ID, uint64) error {
	return nil
}

func (noHosts) ListHosts(context.Context, resource.HostListFilter) ([]resource.Host, error) {
	return nil, nil
}

type noChecks struct{}

func (noChecks) ReconcileHost(context.Context, *resource.Host) (resource.HostObservation, error) {
	return resource.HostObservation{}, nil
}

func TestAPanicDoesNotEndTheJob(t *testing.T) {
	jobtest.SurvivesPanic(t, "join-forget", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
		s, err := New(Stores{Joined: joined{during: work}, Hosts: noHosts{},
			InOneStep: func(context.Context, string, func(context.Context) error) error { return nil }}, noChecks{}, registerer, logger)
		if err != nil {
			t.Fatal(err)
		}
		s.every = jobtest.Every
		s.now = time.Now
		return s.Start
	})
}
