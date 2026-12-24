package cli

import "testing"

func TestQuietCompletion(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		powerShell bool
		args       []string
		want       bool
	}{
		{true, []string{"__complete", "hosts", "show", "we"}, true},
		{true, []string{"__completeNoDesc", "ho"}, true},
		{true, []string{"hosts", "show", "__complete"}, false},
		{true, nil, false},
		{false, []string{"__complete", "ho"}, false},
	} {
		if got := quietCompletion(tc.powerShell, tc.args); got != tc.want {
			t.Errorf("quietCompletion(%t, %q) = %t", tc.powerShell, tc.args, got)
		}
	}
}
