package managedresource

import (
	"strconv"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func queryInt(c echo.Context, name string, target *int) func() error {
	return func() error {
		raw := c.QueryParam(name)
		if raw == "" {
			return nil
		}
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			return strconv.ErrSyntax
		}
		*target = value
		return nil
	}
}

// There are fewer states than this; more is not a filter.
const maxQueryStates = 16

// queryStates reads every "state" parameter; an empty one filters nothing.
func queryStates(c echo.Context, target *[]resource.OperationState) func() error {
	return func() error {
		for _, raw := range c.QueryParams()["state"] {
			if raw == "" {
				continue
			}
			if len(*target) == maxQueryStates {
				return strconv.ErrRange
			}
			*target = append(*target, resource.OperationState(raw))
		}
		return nil
	}
}

func queryTime(c echo.Context, name string, target *time.Time) func() error {
	return func() (err error) {
		if raw := c.QueryParam(name); raw != "" {
			*target, err = time.Parse(time.RFC3339, raw)
		}
		return err
	}
}

// queryFlag reads a parameter that is true or false.
func queryFlag(c echo.Context, name string, target *bool) func() error {
	return func() (err error) {
		if value := c.QueryParam(name); value != "" {
			*target, err = strconv.ParseBool(value)
		}
		return err
	}
}
