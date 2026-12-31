package api_test

import (
	"testing"

	_ "github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

// The CLI may link no module for this, so net/http is asked. It must say what it
// dials, and nothing for a name that it cannot turn into ASCII.
func TestANameInOtherLettersIsReadAsTheConnectionReadsIt(t *testing.T) {
	for host, want := range map[string]string{
		"ops。lan": "ops.lan", "ｏｐｓ.lan": "ops.lan", "bücher.lan": "xn--bcher-kva.lan", "１９２.168.1.20": "192.168.1.20",
		"a\u200d。lan": "", "xn--é.lan": "", "é/x": "", "é@ops.lan": "",
	} {
		if got, err := profile.ASCIIName(host); got != want || (err != nil) != (want == "") {
			t.Errorf("%q = %q, %v, want %q", host, got, err, want)
		}
	}
	for _, pair := range [][2]string{
		{"https://ops.lan", "https://ops。lan。"}, {"https://192.168.1.20", "https://１９２.168.1.20"},
		{"https://bücher.lan", "https://XN--bcher-kva.lan"},
	} {
		if !profile.SameServer(pair[0], pair[1]) {
			t.Errorf("%s and %s are one server", pair[0], pair[1])
		}
	}
	if profile.SameServer("https://bücher.lan", "https://bucher.lan") {
		t.Error("two names are one server")
	}
}
