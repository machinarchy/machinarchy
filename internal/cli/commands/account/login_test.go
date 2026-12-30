package account

import "testing"

func TestSameServer(t *testing.T) {
	for _, pair := range [][2]string{
		{"https://ops.lan", "https://OPS.lan."}, {"https://ops.lan", "https://ops.lan:443"},
		{"https://192.168.1.20", "https://[::ffff:192.168.1.20]"}, {"https://[fe80::1]", "https://[FE80:0::1]"},
		{"http://ops", "http://ops:80/"},
	} {
		if !sameServer(pair[0], pair[1]) {
			t.Errorf("%s and %s are one server", pair[0], pair[1])
		}
	}
	for _, pair := range [][2]string{
		{"https://ops.lan", "http://ops.lan"}, {"https://ops.lan", "https://ops.lan:8443"},
		{"https://ops.lan", "https://ops.home"}, {"https://ops.lan/a", "https://ops.lan/b"},
	} {
		if sameServer(pair[0], pair[1]) {
			t.Errorf("%s and %s are two servers", pair[0], pair[1])
		}
	}
}
