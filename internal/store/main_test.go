package store_test

import (
	"os"
	"testing"

	"github.com/machinarchy/machinarchy/internal/service"
)

// The tests here sign in through the services, on both engines. The cost itself
// is tested in internal/service; a test that needs a slow hash makes its own.
func TestMain(m *testing.M) {
	service.UseCheapPasswordHashesInTests()
	os.Exit(m.Run())
}
