package environments

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// protectedMeanwhile lets an owner's protection commit after the handler has
// done everything but the write.
type protectedMeanwhile struct {
	domain.EnvironmentStore
	protect func()
}

func (p protectedMeanwhile) UpdateEnvironment(ctx context.Context, change domain.EnvironmentChange) (*domain.Environment, error) {
	p.protect()
	return p.EnvironmentStore.UpdateEnvironment(ctx, change)
}

// An operator's change never undoes a protection an owner made at the same
// moment, whether the request leaves the field out or sends false.
func TestAChangeNeverUndoesAProtectionMadeMeanwhile(t *testing.T) {
	for body, want := range map[string]int{
		`{"name":"production","description":"new text"}`:                   http.StatusOK,
		`{"name":"production","description":"new text","protected":false}`: http.StatusForbidden,
	} {
		t.Run(fmt.Sprint(want), func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a directory needs the execute bit
				t.Fatal(err)
			}
			stores, err := store.Open(ctx, store.Config{Engine: store.EngineSQLite, SQLitePath: filepath.Join(dir, "e.db"), EncryptionSecret: "handler-test-key-material-that-is-long-enough"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = stores.Close() })
			env := &domain.Environment{WorkspaceID: 1, Name: "production"}
			if err := stores.Environments.CreateEnvironment(ctx, env); err != nil {
				t.Fatal(err)
			}
			protected := true
			racing := protectedMeanwhile{stores.Environments, func() {
				if _, err := stores.Environments.UpdateEnvironment(ctx, domain.EnvironmentChange{ID: env.ID, WorkspaceID: 1, Name: "production", Protected: &protected}); err != nil {
					t.Fatal(err)
				}
			}}
			request := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			c := echo.New().NewContext(request, recorder)
			c.SetParamNames("id")
			c.SetParamValues(fmt.Sprint(env.ID))
			middleware.SetPrincipal(c, domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleOperator})
			if err := NewHandler(racing).Update(c); err != nil {
				t.Fatal(err)
			}
			got, err := stores.Environments.GetEnvironmentByID(ctx, 1, env.ID)
			if err != nil || !got.Protected {
				t.Errorf("environment afterwards = %+v, %v; want it protected", got, err)
			}
			if recorder.Code != want {
				t.Errorf("status = %d %s, want %d", recorder.Code, recorder.Body, want)
			}
			if want == http.StatusOK && !strings.Contains(recorder.Body.String(), `"protected":true`) {
				t.Errorf("the answer hides the protection: %s", recorder.Body)
			}
		})
	}
}
