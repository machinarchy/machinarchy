package managedresource

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// An "output" event has an id that says which output the client has: a short
// mark for each target, in the order of the Operation. A browser sends the
// last one back when it reconnects, to any server.
const (
	markBytes      = 6
	eventIDVersion = "1."
)

// outputMark is the start of a hash of both streams; zero is no output.
type outputMark [markBytes]byte

// outputSum is a hash of one stream; zero is no output.
type outputSum [sha256.Size]byte

// sentOutput is what one client has of a run's output.
type sentOutput struct {
	marks   []outputMark
	targets []sentTarget
}

type sentTarget struct {
	looked  bool
	version string
	sums    [2]outputSum
}

// newSentOutput starts from the id of an earlier stream, or from nothing when
// it is not one of ours for a run with this many targets.
func newSentOutput(lastEventID string, targets int) *sentOutput {
	s := &sentOutput{marks: make([]outputMark, targets), targets: make([]sentTarget, targets)}
	encoded, ok := strings.CutPrefix(lastEventID, eventIDVersion)
	if !ok || len(encoded) != base64.RawURLEncoding.EncodedLen(targets*markBytes) {
		return s
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return s
	}
	for i := range s.marks {
		copy(s.marks[i][:], raw[i*markBytes:])
	}
	return s
}

func (s *sentOutput) eventID() string {
	raw := make([]byte, 0, len(s.marks)*markBytes)
	for _, mark := range s.marks {
		raw = append(raw, mark[:]...)
	}
	return eventIDVersion + base64.RawURLEncoding.EncodeToString(raw)
}

// send sends each stream of each target whose kept text the client does not
// have. The id moves on only with the last event of a target.
func (s *sentOutput) send(stream eventStream, followed *service.FollowedOperation) error {
	operation := followed.Operation
	for i, target := range operation.Status.Targets {
		sent := &s.targets[i]
		if sent.looked && sent.version == followed.Versions[i] {
			continue
		}
		outputs := [2]resource.TargetOutput{target.OutputOf(operation.ID, resource.StreamStdout, 0), target.OutputOf(operation.ID, resource.StreamStderr, 0)}
		sums := [2]outputSum{sumOutput(outputs[0]), sumOutput(outputs[1])}
		mark := markOutput(target.Spec.HostID, sums)
		// Right after a reconnect only the mark says what the client has.
		first := !sent.looked
		has := first && mark == s.marks[i]
		all := first && s.marks[i] != outputMark{}
		var due []resource.TargetOutput
		for n := range outputs {
			if !has && (all || sums[n] != sent.sums[n]) {
				due = append(due, outputs[n])
			}
		}
		for n, output := range due {
			id := ""
			if n == len(due)-1 {
				s.marks[i] = mark
				id = s.eventID()
			}
			if err := stream.send("output", id, output); err != nil {
				return err
			}
		}
		*sent = sentTarget{looked: true, version: followed.Versions[i], sums: sums}
	}
	return nil
}

func sumOutput(output resource.TargetOutput) outputSum {
	if output.Text == "" && !output.Truncated {
		return outputSum{}
	}
	truncated := "0"
	if output.Truncated {
		truncated = "1"
	}
	return sha256.Sum256([]byte(truncated + output.Text))
}

func markOutput(hostID resource.ID, sums [2]outputSum) outputMark {
	var mark outputMark
	if sums == ([2]outputSum{}) {
		return mark
	}
	hash := sha256.New()
	hash.Write([]byte(hostID))
	hash.Write(sums[0][:])
	hash.Write(sums[1][:])
	copy(mark[:], hash.Sum(nil))
	return mark
}
