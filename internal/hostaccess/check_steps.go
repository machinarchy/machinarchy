package hostaccess

import (
	"errors"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/pkg/sshclient"
)

// stepError is a connector error that knows at which step it happened.
type stepError struct {
	step resource.CheckStepName
	error
}

func (e stepError) Unwrap() error { return e.error }

// notDialed is a connector error from before anything was dialed.
type notDialed struct{ error }

func (e notDialed) Unwrap() error { return e.error }

// classifyStep is classify for a check: it keeps how far the connection came.
func classifyStep(err error) error {
	reason := classify(err)
	switch sshclient.StageOf(err) {
	case sshclient.StageName:
		return stepError{resource.CheckStepAddress, reason}
	case sshclient.StagePort:
		return stepError{resource.CheckStepPort, reason}
	case sshclient.StageHostKey:
		return stepError{resource.CheckStepHostKey, reason}
	case sshclient.StageLogin:
		return stepError{resource.CheckStepLogin, reason}
	case sshclient.StageUnknown:
		return notDialed{reason}
	}
	return reason
}

// failedSteps are the steps of a check that ended with err, which the Host
// shows as reason.
func failedSteps(err error, reason string) []resource.CheckStep {
	var at stepError
	switch {
	case errors.Is(err, domain.ErrTargetNotAllowed):
		// Some rules refuse before the name is looked up. The step before says
		// nothing, so that nobody reads an answer of DNS out of a refusal.
		return resource.CheckSteps(resource.CheckStepPort, reason, false)
	case errors.As(err, &at):
		return resource.CheckSteps(at.step, reason, true)
	case errors.Is(err, ErrHostKey):
		return resource.CheckSteps(resource.CheckStepHostKey, reason, false) // no key to compare with: nothing was dialed
	}
	return resource.CheckSteps("", "", false) // the server's own limits: nothing was dialed
}

// scannedSteps are the steps of a check that ends at the Host's key, which a
// scan has shown. A scan that was reused was not made now, and says so.
func scannedSteps(reason string, keys []resource.ObservedHostKey, reused bool) []resource.CheckStep {
	steps := resource.CheckSteps(resource.CheckStepHostKey, reason, true)
	if !reused || len(keys) == 0 {
		return steps
	}
	seen := slices.MinFunc(keys, func(a, b resource.ObservedHostKey) int { return a.LastSeenAt.Compare(b.LastSeenAt) }).LastSeenAt
	for i := range steps {
		if steps[i].State != resource.CheckStepNotChecked {
			steps[i].LastKnownAt = &seen
		}
	}
	return steps
}

// withExecutor fills the last step from what the last run found. A check sends
// no command, so it cannot look now.
func withExecutor(steps []resource.CheckStep, condition resource.Condition, at time.Time) []resource.CheckStep {
	last := &steps[len(steps)-1]
	last.State, last.Reason, last.LastKnownAt = resource.CheckStepFailed, condition.Reason, &at
	if condition.Status == resource.ConditionTrue {
		last.State = resource.CheckStepOK
	}
	return steps
}
