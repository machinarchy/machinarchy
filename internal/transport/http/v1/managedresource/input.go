package managedresource

import (
	"github.com/machinarchy/machinarchy/internal/domain"
)

type inputError string

func (e inputError) Error() string        { return string(e) }
func (e inputError) Is(target error) bool { return target == domain.ErrInvalidInput }

func domainInput(message string) error { return inputError(message) }
