package service

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestSubmitRequestFingerprint(t *testing.T) {
	t.Parallel()
	of := func(r SubmitRequest) []byte {
		t.Helper()
		out, err := r.fingerprint()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	capability := func(input string) SubmitRequest {
		return SubmitRequest{HostIDs: []resource.ID{"b", "a"}, Task: resource.TaskSpec{Name: "service.status", Input: json.RawMessage(input)}}
	}
	first := capability(`{"service":"nginx","n":12345678901234567890}`)
	if !bytes.Equal(of(first), of(capability(`{ "n": 12345678901234567890, "service": "nginx" }`))) {
		t.Error("member order or spacing changed the fingerprint")
	}
	if bytes.Equal(of(first), of(capability(`{"service":"nginx","n":12345678901234567891}`))) {
		t.Error("different numbers gave the same fingerprint")
	}
	if first.HostIDs[0] != "b" {
		t.Error("the caller's host order was changed")
	}
}
