package profile

import "testing"

func TestSameServer(t *testing.T) {
	for _, pair := range [][2]string{
		{"https://ops.lan", "https://OPS.lan."}, {"https://ops.lan", "https://ops.lan:443"},
		{"https://192.168.1.20", "https://[::ffff:192.168.1.20]"}, {"https://[fe80::1]", "https://[FE80:0::1]"},
		{"http://ops", "http://ops:80/"}, {"https://ops.lan", "https://ops.lan:0443"},
	} {
		if !SameServer(pair[0], pair[1]) {
			t.Errorf("%s and %s are one server", pair[0], pair[1])
		}
	}
	for _, pair := range [][2]string{
		{"https://ops.lan", "http://ops.lan"}, {"https://ops.lan", "https://ops.lan:8443"},
		{"https://ops.lan", "https://ops.home"}, {"https://ops.lan/a", "https://ops.lan/b"},
		{"https://ops.lan:443", "https://ops.lan:65979"},
	} {
		if SameServer(pair[0], pair[1]) {
			t.Errorf("%s and %s are two servers", pair[0], pair[1])
		}
	}
	if !SameAddress("https://ops.lan/a", "https://OPS.lan:443/b") || SameAddress("https://ops.lan", "https://ops.lan:8443") {
		t.Error("an address is the scheme, host and port")
	}
}

// What cannot be read is refused: a port that is none, and a name in other
// letters as long as nothing can turn it into ASCII.
func TestAnAddressThatCannotBeReadIsNotValid(t *testing.T) {
	for _, address := range []string{"https://ops.lan:65979", "https://ops。lan", "https://127.1", "https://10.0.0.01", "https://0x7f000001", "https://1.2.3.4..", "https://[::ffff:1.2.3.04]"} {
		if ValidateServer(address) == nil {
			t.Errorf("%q is accepted", address)
		}
	}
	for _, address := range []string{"https://10.0.0.1.", "https://node1", "https://4u.lan", "https://10.lan", "https://0xgood", "https://[fe80::1%25en0]", "https://my_host"} {
		if err := ValidateServer(address); err != nil {
			t.Errorf("%q is refused: %v", address, err)
		}
	}
}

func TestPinnedAtPrefersTheSamePath(t *testing.T) {
	s := &Store{doc: File{Servers: map[string]Server{
		"a": {URL: "https://ops.lan/a", CAOnly: true}, "b": {URL: "https://ops.lan", CAOnly: true}, "c": {URL: "https://ops.home"},
	}}}
	for address, want := range map[string]string{"https://ops.lan": "b", "https://ops.lan/x": "a", "https://ops.home": "", "http://ops.lan": ""} {
		if name, _, ok := s.PinnedAt(address); name != want || ok != (want != "") {
			t.Errorf("%s = %q, want %q", address, name, want)
		}
	}
}
