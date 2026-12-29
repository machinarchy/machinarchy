package service

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Looking for the name that was meant takes longer the more a workspace holds,
// so it is done for the first mistakes only.
func TestImportLooksForSimilarNamesOnlySoOften(t *testing.T) {
	t.Parallel()
	names := make([]string, 5000)
	for i := range names {
		names[i] = fmt.Sprintf("%s%04d", strings.Repeat("a", 59), i)
	}
	r := &importRun{}
	start, meant := time.Now(), 0
	for range 200 { // as many as an import has lines
		if r.didYouMean(strings.Repeat("a", 59)+"000x", names) != "" {
			meant++
		}
	}
	t.Log(time.Since(start))
	if meant != 50 {
		t.Errorf("%d answers name a similar word, want 50", meant)
	}
}
