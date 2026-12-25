package resource

import "time"

// CheckStepName is one step on the way to a Host that can run commands over SSH.
type CheckStepName string

// The steps, in the order they happen.
const (
	CheckStepAddress  CheckStepName = "address"
	CheckStepPort     CheckStepName = "port"
	CheckStepHostKey  CheckStepName = "hostKey"
	CheckStepLogin    CheckStepName = "login"
	CheckStepExecutor CheckStepName = "executor"
)

// CheckStepState is the outcome of one step.
type CheckStepState string

const (
	CheckStepOK CheckStepState = "ok"
	// CheckStepFailed: the check stopped here, also when it waits for a person
	// to compare a host key.
	CheckStepFailed CheckStepState = "failed"
	// CheckStepNotChecked: an earlier step stopped the check, or nothing is
	// known about this one.
	CheckStepNotChecked CheckStepState = "notChecked"
)

// CheckStep is one step of a Host check.
type CheckStep struct {
	Name  CheckStepName  `json:"name"`
	State CheckStepState `json:"state"`
	// Reason is a Host condition reason: why the step failed, or for the
	// executor what is known.
	Reason string `json:"reason,omitempty"`
	// LastKnownAt is set when the check did not look now and shows what was
	// seen then: always for the executor, whose test would need a command, and
	// for a Host that waits for approval and whose keys were read shortly before.
	LastKnownAt *time.Time `json:"lastKnownAt,omitempty"`
	// Explanation says what the reason of a failed step means.
	Explanation *Explanation `json:"explanation,omitempty"`
}

// sshCheckSteps are the steps that open a connection.
var sshCheckSteps = []CheckStepName{CheckStepAddress, CheckStepPort, CheckStepHostKey, CheckStepLogin}

// CheckSteps returns the steps of a check that stopped at failed for reason.
// passed says that the ones before it are known to be fine. Without a failed
// step every one has the state that passed says. The executor is not checked.
func CheckSteps(failed CheckStepName, reason string, passed bool) []CheckStep {
	state := CheckStepNotChecked
	if passed {
		state = CheckStepOK
	}
	steps := make([]CheckStep, 0, len(sshCheckSteps)+1)
	for _, name := range sshCheckSteps {
		step := CheckStep{Name: name, State: state}
		if name == failed {
			step.State, step.Reason = CheckStepFailed, reason
			state = CheckStepNotChecked
		}
		steps = append(steps, step)
	}
	return append(steps, CheckStep{Name: CheckStepExecutor, State: CheckStepNotChecked})
}
