package resource

import (
	"bytes"
	"strings"
	"testing"
)

const testSecret = "s3cret-Value!"

func testMasker(forms ...string) *OutputMasker {
	var b [][]byte
	for _, f := range forms {
		b = append(b, []byte(f))
	}
	return NewOutputMasker(b)
}

// poll applies what a status reply for from=c.NextFrom would return.
func poll(c *StreamCapture, m *OutputMasker, host []byte, written, chunk int, final bool) {
	from := int(c.NextFrom(m.Edge()))
	from = min(from, written)
	if from >= CaptureHeadBytes && written-from > chunk {
		from = written - chunk // the runner skips ahead
	}
	end := min(from+chunk, written)
	c.ApplyMasked(m, int64(from), int64(written), host[from:end], final)
}

func TestMaskOverlappingMatches(t *testing.T) {
	data := []byte("xabababay")
	testMasker("ababa").Mask(data)
	if string(data) != "x*******y" {
		t.Fatalf("masked = %q", data)
	}
	data = []byte("one-two-three")
	testMasker("one-two", "two-thr").Mask(data)
	if string(data) != "***********ee" {
		t.Fatalf("masked = %q", data)
	}
}

func TestApplyMaskedSplitAtEveryPosition(t *testing.T) {
	host := []byte("before " + testSecret + " after the value, then more text")
	want := strings.Replace(string(host), testSecret, strings.Repeat("*", len(testSecret)), 1)
	for split := 0; split <= len(host); split++ {
		m, c := testMasker(testSecret), &StreamCapture{}
		poll(c, m, host, split, 1<<15, false)
		if got := string(c.Head); !strings.HasPrefix(want, got) {
			t.Fatalf("split %d: committed %q", split, got)
		}
		// A match that starts in the committed part is committed whole.
		if start := int64(7); c.Next > start && c.Next < start+int64(len(testSecret)) {
			t.Fatalf("split %d: commit point %d inside the match", split, c.Next)
		}
		poll(c, m, host, len(host), 1<<15, true)
		if text, omitted := c.Render(); text != want || omitted != 0 || c.Next != int64(len(host)) {
			t.Fatalf("split %d: %q, omitted %d, next %d", split, text, omitted, c.Next)
		}
	}
}

// Two matches that overlap across a commit point are both masked.
func TestApplyMaskedOverlapAcrossCommit(t *testing.T) {
	host := []byte("..abcdefgh-ijklmnop.. and a tail long enough")
	m := testMasker("abcdefgh", "gh-ijklm")
	want := append([]byte(nil), host...)
	m.Mask(want)
	for split := 0; split <= len(host); split++ {
		c := &StreamCapture{}
		poll(c, m, host, split, 1<<15, false)
		poll(c, m, host, len(host), 1<<15, true)
		if text, _ := c.Render(); text != string(want) {
			t.Fatalf("split %d: %q, want %q", split, text, want)
		}
	}
}

// No piece of the value survives a skipped part, wherever the value lies,
// and what is dropped does not depend on the bytes.
func TestApplyMaskedSkippedBytes(t *testing.T) {
	const chunk = 32 << 10
	m := testMasker(testSecret)
	total := CaptureHeadBytes + 3*chunk
	run := func(host []byte) StreamCapture {
		c := StreamCapture{}
		poll(&c, m, host, CaptureHeadBytes+200, chunk, false)
		poll(&c, m, host, total, chunk, true) // skips to the last chunk
		return c
	}
	plain := run(bytes.Repeat([]byte("."), total))
	cut := total - chunk
	for at := cut - len(testSecret) - 2; at <= cut+len(testSecret)+2; at++ {
		host := bytes.Repeat([]byte("."), total)
		copy(host[at:], testSecret)
		c := run(host)
		text, omitted := c.Render()
		for _, piece := range []string{"s3c", "ue!"} {
			if strings.Contains(text, piece) {
				t.Fatalf("at %d: %q survived", at, piece)
			}
		}
		if c.Next != plain.Next || len(c.Tail) != len(plain.Tail) || len(c.Head) != len(plain.Head) || omitted == 0 {
			t.Fatalf("at %d: trimming depends on the bytes", at)
		}
	}
}

// A target that ends without a final read never stores the held bytes.
func TestApplyMaskedHoldsBackUntilFinal(t *testing.T) {
	host := []byte("output ends with " + testSecret[:6])
	m, c := testMasker(testSecret), &StreamCapture{}
	poll(c, m, host, len(host), 1<<15, false)
	if c.Next != int64(len(host)-m.Edge()) {
		t.Fatalf("next = %d", c.Next)
	}
	live := LiveOutput{Stdout: *c}
	if result := live.Result(nil, "unreachable"); strings.Contains(result.Stdout, "s3c") || !result.Truncated {
		t.Fatalf("result = %+v", result)
	}
	target := OperationTarget{State: TargetRunning, Live: &live}
	if out := target.OutputOf("op", StreamStdout, 0); out.Truncated || out.Next != c.Next || out.Bytes != int64(len(host)) {
		t.Fatalf("live output = %+v", out)
	}
}

func TestApplyMaskedTooLongToMask(t *testing.T) {
	m := testMasker(strings.Repeat("k", MaxMaskedFormBytes+1))
	c := &StreamCapture{}
	c.ApplyMasked(m, 0, 10, []byte("kkkkkkkkkk"), true)
	if text, omitted := c.Render(); strings.Contains(text, "k") || omitted != 10 || !c.CaughtUp() || !m.Withholds() {
		t.Fatalf("render = %q, %d", text, omitted)
	}
}
