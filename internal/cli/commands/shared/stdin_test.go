package shared

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestInputDropsOneByteOrderMark(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"":                   "",
		"a":                  "a",
		"secret\r\n":         "secret\r\n",
		"\ufeff":             "",
		"\ufeffsecret\r\n":   "secret\r\n",
		"\ufeff\ufeffx":      "\ufeffx",
		"x\ufeff":            "x\ufeff",
		"\xef\xbb":           "\xef\xbb",
		"\u00e4\u00f6secret": "\u00e4\u00f6secret",
	} {
		got, err := io.ReadAll(Input(iotest.OneByteReader(strings.NewReader(in))))
		if err != nil || string(got) != want {
			t.Errorf("Input(%q) = %q, %v, want %q", in, got, err, want)
		}
	}

	broken := errors.New("broken pipe")
	if _, err := io.ReadAll(Input(iotest.ErrReader(broken))); !errors.Is(err, broken) {
		t.Errorf("err = %v", err)
	}
}
