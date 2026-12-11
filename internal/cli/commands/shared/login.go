package shared

import (
	"errors"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
)

func InputRequired(flag, next string) error {
	m := msg.Get("input.required").With(msg.Vars{"flag": flag, "why": "input is not a terminal or --no-input is set", "next": next})

	return clierr.Detailed(clierr.ExitUsage, errors.New(m.Primary), m.Why, m.Next)
}

func Plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}

	return fmt.Sprintf("%d %ss", n, unit)
}
