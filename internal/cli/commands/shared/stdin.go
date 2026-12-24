package shared

import (
	"bytes"
	"errors"
	"io"
)

// Input reads what was piped to the CLI, without a UTF-8 byte order mark at
// its start. Windows PowerShell 5.1 puts one there when the console is set to
// UTF-8, and it would become part of a password or a token.
func Input(in io.Reader) io.Reader { return &input{in: in} }

type input struct {
	in      io.Reader
	started bool
}

func (i *input) Read(p []byte) (int, error) {
	if !i.started {
		i.started = true
		mark := []byte("\ufeff")
		head := make([]byte, len(mark))
		n, err := io.ReadFull(i.in, head)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return 0, err
		}
		if head = head[:n]; !bytes.Equal(head, mark) {
			i.in = io.MultiReader(bytes.NewReader(head), i.in)
		}
	}

	return i.in.Read(p)
}
