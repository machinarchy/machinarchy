package bootstrap

import (
	"os"
	"testing"

	"github.com/machinarchy/machinarchy/internal/service"
)

// These tests sign in dozens of times. The cost itself is tested in
// internal/service.
func TestMain(m *testing.M) {
	service.UseCheapPasswordHashesInTests()
	os.Exit(m.Run())
}
