package hosts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

const (
	// checksAtOnce bounds how many servers the control plane connects to at
	// once for one command, and how fast the command spends its rate limit.
	checksAtOnce = 4
	// A check refused by the rate limit is sent again, this many times in all,
	// unless the server asks for a longer pause than maxCheckPause.
	checkAttempts = 10
	maxCheckPause = 30 * time.Second

	reasonNotChecked = "NotChecked"
)

// checkedHost is the line of one host when several are checked. Error is set
// when the server gave no answer about the host.
type checkedHost struct {
	Name      string     `json:"name" yaml:"name"`
	HostID    string     `json:"hostId" yaml:"hostId"`
	Ready     bool       `json:"ready" yaml:"ready"`
	Reachable bool       `json:"reachable" yaml:"reachable"`
	Reason    string     `json:"reason" yaml:"reason"`
	Message   string     `json:"message,omitempty" yaml:"message,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty" yaml:"checkedAt,omitempty"`
	Error     string     `json:"error,omitempty" yaml:"error,omitempty"`

	Explanation *api.CodeExplanation `json:"explanation,omitempty" yaml:"explanation,omitempty"`
	Steps       []api.CheckStep      `json:"steps,omitempty" yaml:"steps,omitempty"`
}

func checkManyHosts(command *cobra.Command, f *cli.Factory, names []string, selector string) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return err
	}
	selected, err := selectHosts(command.Context(), f, client, names, selector)
	if err != nil {
		return err
	}
	results, err := checkHosts(command.Context(), client, selected)
	if err != nil {
		return err
	}
	notReady := 0
	for _, result := range results {
		if !result.Ready {
			notReady++
		}
	}
	if printer.Format() != output.FormatTable {
		err = printer.Document(results)
	} else {
		err = printChecks(command, printer, results, notReady)
	}
	if err != nil || notReady == 0 {
		return err
	}

	return clierr.Detailed(clierr.ExitFailure,
		fmt.Errorf("%d of %s checked not ready", notReady, shared.Plural(len(results), "host")),
		"", "machinarchy hosts check NAME")
}

// selectHosts resolves the names, or else lists the hosts with the tags (all
// hosts for an empty selector). Every name must exist before any is checked.
func selectHosts(ctx context.Context, f *cli.Factory, client api.Client, names []string, selector string) ([]api.Host, error) {
	environmentID, err := shared.ScopeEnvironment(ctx, client, f.Config().Environment())
	if err != nil {
		return nil, err
	}
	all, err := shared.ListAllHosts(ctx, client, api.HostQuery{EnvironmentID: environmentID, Selector: selector})
	if err != nil {
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	if len(names) == 0 {
		if len(all) == 0 {
			return nil, clierr.Newf(clierr.ExitNotFound, "", "no host matched, so nothing was checked")
		}

		return all, nil
	}
	selected := make([]api.Host, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		host, err := shared.PickHost(all, name)
		if err != nil {
			return nil, err
		}
		if !seen[host.Metadata.ID] {
			seen[host.Metadata.ID] = true
			selected = append(selected, host)
		}
	}

	return selected, nil
}

// checkHosts checks the hosts, a few at once, and orders those that are not
// ready first. One host's failure is its line; only a refused sign-in or an
// interrupt stops the rest, because every other check would fail the same way.
func checkHosts(parent context.Context, client api.Client, hosts []api.Host) ([]checkedHost, error) {
	ctx, stop := context.WithCancelCause(parent)
	defer stop(nil)
	results := make([]checkedHost, len(hosts))
	slots := make(chan struct{}, checksAtOnce)
	var wg sync.WaitGroup
	for i, host := range hosts {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			result, err := checkOne(ctx, client, host)
			var apiErr *api.Error
			if errors.As(err, &apiErr) && apiErr.Unauthorized() {
				stop(err)
			}
			results[i] = result
		}()
	}
	wg.Wait()
	if cause := context.Cause(ctx); cause != nil {
		return nil, fmt.Errorf("check hosts: %w", cause)
	}
	slices.SortFunc(results, func(a, b checkedHost) int {
		if a.Ready != b.Ready {
			if a.Ready {
				return 1
			}

			return -1
		}

		return strings.Compare(a.Name, b.Name)
	})

	return results, nil
}

func checkOne(ctx context.Context, client api.Client, host api.Host) (checkedHost, error) {
	result := checkedHost{Name: host.Metadata.Name, HostID: host.Metadata.ID}
	check, err := checkPatiently(ctx, client, host.Metadata.ID)
	if err != nil {
		result.Reason, result.Error = reasonNotChecked, err.Error()

		return result, err
	}
	result.Ready, result.Reachable = check.Ready, check.Reachable
	result.Reason, result.Message, result.CheckedAt = check.Reason, check.Message, &check.CheckedAt
	result.Explanation, result.Steps = check.Explanation, check.Steps

	return result, nil
}

// checkPatiently waits out the server's rate limit, so that a long list does
// not report hosts that were never tried.
func checkPatiently(ctx context.Context, client api.Client, id string) (*api.HostCheck, error) {
	for attempt := 1; ; attempt++ {
		check, err := client.CheckHost(ctx, id)
		var apiErr *api.Error
		if !errors.As(err, &apiErr) || !apiErr.RateLimited() ||
			attempt == checkAttempts || apiErr.RetryAfter > maxCheckPause {
			return check, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(max(apiErr.RetryAfter, time.Second)):
		}
	}
}

func printChecks(command *cobra.Command, printer *output.Printer, results []checkedHost, notReady int) error {
	rows := make([][]string, 0, len(results))
	for _, result := range results {
		name, state, reason, next := sanitize.Line(result.Name), "ready", result.Reason, "-"
		switch {
		case result.Error != "":
			state, reason = "not checked", result.Error
		case !result.Ready:
			state, next = "not ready", checkNextStep(name, result.Reason)
			if e := result.Explanation; e != nil {
				reason = e.Summary + " (" + result.Reason + ")"
			}
		}
		rows = append(rows, []string{name, state, sanitize.Line(reason), next})
	}
	if err := printer.Table([]string{"NAME", "STATE", "REASON", "NEXT"}, rows); err != nil {
		return err
	}
	_, err := fmt.Fprintf(command.OutOrStdout(), "%d ready, %d not ready\n", len(results)-notReady, notReady)

	return err
}
