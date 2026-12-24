package bootconfig

import (
	"strings"
	"testing"
)

func TestCheckCommandLine(t *testing.T) {
	const secret = "0123456789abcdef0123456789abcdef"
	for name, tc := range map[string]struct {
		env  map[string]string
		args []string
		want string // part of the error; "" means valid
	}{
		"valid":                   {},
		"production without CORS": {env: map[string]string{"MACHINARCHY_CORS_ALLOWED_ORIGINS": ""}, want: "MACHINARCHY_CORS_ALLOWED_ORIGINS"},
		"wrong value":             {env: map[string]string{"MACHINARCHY_SSH_ALLOWED_CIDRS": "10.0.0.0/99"}, want: "MACHINARCHY_SSH_ALLOWED_CIDRS"},
		"short secret":            {env: map[string]string{"MACHINARCHY_ENCRYPTION_SECRET": "tooshort-s3cret"}, want: "MACHINARCHY_ENCRYPTION_SECRET"},
		"flag":                    {args: []string{"--log-level", "loud"}, want: "MACHINARCHY_LOG_LEVEL"},
	} {
		t.Run(name, func(t *testing.T) {
			setCommonEnv(t)
			t.Setenv("MACHINARCHY_ENVIRONMENT", "production")
			t.Setenv("MACHINARCHY_SSH_ALLOWED_CIDRS", "10.0.0.0/8")
			t.Setenv("MACHINARCHY_CORS_ALLOWED_ORIGINS", "https://m.example.test")
			t.Setenv("MACHINARCHY_ENCRYPTION_SECRET", secret)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			err := CheckCommandLine(tc.args)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("error = %v, want none", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("error = %v, want it to name %s", err, tc.want)
			case err != nil && strings.Contains(err.Error(), "s3cret"):
				t.Fatalf("the error shows the secret: %v", err)
			}
		})
	}
}
