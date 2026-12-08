package resource

import "bytes"

// Output masking (ADR-072 §2): the bytes of a target's own credential are
// replaced in that target's output before it is encrypted and stored.

// MaxMaskedFormBytes bounds the longest form that can be matched: a detached
// poll re-reads and holds back that much, and still has to make progress
// within one chunk. Output for a target whose credential has a longer form is
// not stored at all.
const MaxMaskedFormBytes = 12 << 10

// maskByte replaces each matched byte, so offsets and sizes stay true.
const maskByte = '*'

// OutputMasker masks the known forms of one credential. It holds copies of
// the secret: Wipe it after use, and never log or serialize it.
type OutputMasker struct {
	forms    [][]byte
	edge     int
	withhold bool
}

// NewOutputMasker builds a masker that matches forms. It takes ownership of
// the slices.
func NewOutputMasker(forms [][]byte) *OutputMasker {
	m := &OutputMasker{forms: forms}
	for _, form := range forms {
		if len(form) > MaxMaskedFormBytes {
			m.withhold = true
		}
		m.edge = max(m.edge, len(form)-1)
	}
	if m.withhold {
		m.edge = 0
	}
	return m
}

// WithholdingMasker is for output whose secrets are not known: nothing of its
// free text may be kept.
func WithholdingMasker() *OutputMasker { return &OutputMasker{withhold: true} }

// Edge is L-1, where L is the longest form: how far a match can reach past
// a cut in the output.
func (m *OutputMasker) Edge() int { return m.edge }

// Withholds reports that the output cannot be masked and must not be stored.
func (m *OutputMasker) Withholds() bool { return m.withhold }

// Mask replaces every occurrence of every form in data, in place.
func (m *OutputMasker) Mask(data []byte) { m.mask(data, 0) }

// mask is Mask, and returns where the last match that starts before limit
// ends (at least limit).
func (m *OutputMasker) mask(data []byte, limit int) int {
	// Every form is searched in the unmasked bytes, so that one match does
	// not hide another that overlaps it.
	var starts, ends []int
	end := limit
	for _, form := range m.forms {
		marked := 0
		for from := 0; len(form) > 0; {
			i := bytes.Index(data[from:], form)
			if i < 0 {
				break
			}
			i += from
			if i < limit {
				end = max(end, i+len(form))
			}
			starts, ends = append(starts, max(i, marked)), append(ends, i+len(form))
			marked, from = i+len(form), i+1
		}
	}
	for n, start := range starts {
		for i := start; i < ends[n]; i++ {
			data[i] = maskByte
		}
	}
	return end
}

// Wipe zeroes the forms. The masker matches nothing afterwards.
func (m *OutputMasker) Wipe() {
	for _, form := range m.forms {
		clear(form)
	}
	m.forms = nil
}
