package configs

import (
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A batch that ran out of time goes on before the oldest thing it left, also
// when that is of another workspace than what it handled last.
func TestBeforeFirst(t *testing.T) {
	found := []oldWork{{1, "a", "1"}, {2, "b", "2"}, {1, "c", "3"}, {2, "d", "4"}}
	after := resource.WorkCursor{At: "0", ID: "z"}
	for name, tc := range map[string]struct {
		left map[string]bool
		want resource.WorkCursor
	}{
		"the first":            {map[string]bool{"a": true, "d": true}, after},
		"one between":          {map[string]bool{"b": true, "d": true}, resource.WorkCursor{At: "1", ID: "a"}},
		"the last":             {map[string]bool{"d": true}, resource.WorkCursor{At: "3", ID: "c"}},
		"nothing was left out": {nil, resource.WorkCursor{At: "4", ID: "d"}},
	} {
		if got := beforeFirst(found, tc.left, after); got != tc.want {
			t.Errorf("%s = %+v, want %+v", name, got, tc.want)
		}
	}
}
