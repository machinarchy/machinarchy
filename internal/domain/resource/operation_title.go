package resource

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxOperationTitle is the most characters of a command a list shows.
const MaxOperationTitle = 200

// plainArgument needs no quotes to be read as one argument.
var plainArgument = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+,-]+$`)

// CommandTitle is argv on one line, as a person would type it, cut to
// MaxOperationTitle characters. Control and formatting characters are spelled
// out as \u{1b}: they could make the line look like something else.
//
// It holds arguments: show it only to who may see those of the run.
func CommandTitle(argv []string) string {
	var line strings.Builder
	for i, arg := range argv {
		if i > 0 {
			line.WriteByte(' ')
		}
		if !plainArgument.MatchString(arg) {
			arg = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
		}
		for _, r := range arg {
			if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
				fmt.Fprintf(&line, `\u{%x}`, r)
			} else {
				line.WriteRune(r)
			}
		}
		if line.Len() > MaxOperationTitle*utf8.UTFMax {
			break // the rest is cut below
		}
	}
	title := []rune(line.String())
	if len(title) <= MaxOperationTitle {
		return string(title)
	}
	return string(title[:MaxOperationTitle-1]) + "…"
}
