package resource

import (
	"crypto/sha256"
	"encoding/hex"
)

// LeftOutAgent says why a host with the agent is left out of a program.
const LeftOutAgent = "reached through an agent, which runs capabilities, not programs"

// MaxLeftOutHosts bounds the hosts one run leaves out: the run keeps all their
// names, and every read of it brings them.
const MaxLeftOutHosts = 1000

// LeftOutHost is a host that a rule selects and a run does not take, and why.
type LeftOutHost struct {
	HostID      ID     `json:"hostId"`
	DisplayName string `json:"displayName"`
	Reason      string `json:"reason"`
}

// LeaveOut moves the hosts that have a reason from Matched to LeftOut. The hash
// then covers both lists, so a run is bound to what runs and to what does not.
func (s *HostTargetSet) LeaveOut(reasons map[ID]string) {
	matched, left := make([]Host, 0, len(s.Matched)), []Host{}
	for _, host := range s.Matched {
		reason, found := reasons[host.Metadata.ID]
		if !found {
			matched = append(matched, host)
			continue
		}
		left = append(left, host)
		s.LeftOut = append(s.LeftOut, LeftOutHost{HostID: host.Metadata.ID, DisplayName: host.Metadata.Name, Reason: reason})
	}
	if len(left) == 0 {
		return
	}
	s.Matched = matched
	digest := sha256.Sum256([]byte("run " + HostTargetsHash(matched) + " left out " + HostTargetsHash(left)))
	s.TargetsHash = hex.EncodeToString(digest[:])
}
