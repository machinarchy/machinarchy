package resource

import "strings"

// Ran says whether the task ran on the Host.
type Ran string

const (
	RanYes Ran = "yes"
	RanNo  Ran = "no"
	// RanUnknown: it may have run, in full or in part. Look before running it
	// again.
	RanUnknown Ran = "unknown"
)

// Explanation says in everyday words what a code means and what to do. The API
// adds it to an answer; it is never stored, so its text can change at any time
// and is not part of the contract. The code is.
type Explanation struct {
	// Summary is what happened.
	Summary string `json:"summary"`
	// Ran is empty for a Host condition, which is not about a task.
	Ran Ran    `json:"ran,omitempty"`
	Why string `json:"why"`
	// Next is the one next step, and Command the CLI command for it.
	Next    string `json:"next"`
	Command string `json:"command,omitempty"`
}

// ExplainErrorClass explains the error class of a target. A Host may report a
// class of its own, so one that is not in the catalogue is explained too.
func ExplainErrorClass(class ErrorClass) Explanation {
	if same, ok := launchClasses[class]; ok {
		class = same
	}
	if explanation, ok := errorExplanations[class]; ok {
		return explanation
	}
	return Explanation{Summary: "The host reported a problem this server has no explanation for.", Ran: RanUnknown,
		Why: "The code comes from the host's agent or executor, which may be newer than this server.", Next: lookFirst, Command: showOutput}
}

// ExplainPlanError explains why a plan has no result from a Host; nil for a
// class that is not in the catalogue. A plan runs nothing, so it says nothing
// about that, and it leaves out a command that repeats a run.
func ExplainPlanError(class ErrorClass, host string) *Explanation {
	if same, ok := launchClasses[class]; ok {
		class = same
	}
	explanation, ok := errorExplanations[class]
	if !ok {
		return nil
	}
	explanation.Ran = ""
	if strings.Contains(explanation.Command, "{run}") {
		explanation.Command = ""
	}
	return explanation.fill(host, "")
}

// ExplainHostReason explains the reason of a Host condition that is not True.
func ExplainHostReason(reason, host string) *Explanation {
	explanation, ok := hostExplanations[reason]
	if !ok {
		return nil
	}
	return explanation.fill(host, "")
}

// ExplainCheckStep explains why a step of a Host check failed. The same reason
// can mean something else at another step: a timeout after the port answered is
// no firewall.
func ExplainCheckStep(step CheckStepName, reason, host string) *Explanation {
	if explanation, ok := checkStepExplanations[checkStepReason{step, reason}]; ok {
		return explanation.fill(host, "")
	}
	return ExplainHostReason(reason, host)
}

// fill puts the names into the command, quoted for a shell.
func (e Explanation) fill(host string, run ID) *Explanation {
	short := string(run)
	if len(short) > 8 {
		short = short[:8]
	}
	e.Command = strings.NewReplacer("{host}", shellWord(host), "{run}", "r-"+short).Replace(e.Command)
	return &e
}

// shellWord quotes a name that a shell would not take as one plain word. A
// Host's name may hold any character.
func shellWord(word string) string {
	plain := word != ""
	for _, r := range word {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("._-:@/", r) {
			plain = false
		}
	}
	if plain {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// Explained returns a copy of the Operation whose failed targets say what
// their error class means.
func (o *Operation) Explained() *Operation {
	if o == nil {
		return nil
	}
	out := *o
	out.Status.Targets = append([]OperationTarget(nil), o.Status.Targets...)
	for i := range out.Status.Targets {
		target := &out.Status.Targets[i]
		if target.Result == nil || target.Result.ErrorClass == "" {
			continue
		}
		explanation := ExplainErrorClass(target.Result.ErrorClass)
		if target.Attempts > 1 && explanation.Ran == RanNo {
			// The class is the last attempt's. An earlier one may have run.
			explanation.Ran = RanUnknown
			explanation.Why += " This was not the first try, and an earlier one may have run."
		}
		result := *target.Result
		result.Explanation = explanation.fill(target.Spec.DisplayName, o.ID)
		target.Result = &result
	}
	return &out
}

// Explained returns a copy of the Host whose conditions say what is wrong. A
// reason that several conditions share is explained once.
func (h *Host) Explained() *Host {
	if h == nil {
		return nil
	}
	out := *h
	out.Status.Conditions = append([]Condition(nil), h.Status.Conditions...)
	said := map[string]bool{}
	for i := range out.Status.Conditions {
		condition := &out.Status.Conditions[i]
		if condition.Status == ConditionTrue || said[condition.Reason] {
			continue
		}
		condition.Explanation = ExplainHostReason(condition.Reason, h.Metadata.Name)
		said[condition.Reason] = true
	}
	return &out
}
