package resource_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestConfigSourceValidate(t *testing.T) {
	valid := resource.ConfigSource{Repository: "https://git.example/ops/config.git", Commit: strings.Repeat("a1", 20), Path: "web/motd.yaml"}
	accepted := map[string]func(*resource.ConfigSource){
		"https":          func(*resource.ConfigSource) {},
		"SHA-256 commit": func(s *resource.ConfigSource) { s.Commit = strings.Repeat("0f", 32) },
		"short SSH form": func(s *resource.ConfigSource) { s.Repository = "git.example:ops/config.git" },
		"local path":     func(s *resource.ConfigSource) { s.Repository = "/srv/git/config@v2" },
		"dots in a name": func(s *resource.ConfigSource) { s.Path = "..motd/.hidden" },
	}
	for name, change := range accepted {
		source := valid
		change(&source)
		if err := source.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	refused := map[string]func(*resource.ConfigSource){
		"no commit":           func(s *resource.ConfigSource) { s.Commit = "" },
		"short commit":        func(s *resource.ConfigSource) { s.Commit = "a1b2c3d" },
		"uppercase commit":    func(s *resource.ConfigSource) { s.Commit = strings.Repeat("A1", 20) },
		"no path":             func(s *resource.ConfigSource) { s.Path = "" },
		"absolute path":       func(s *resource.ConfigSource) { s.Path = "/etc/motd" },
		"parent segment":      func(s *resource.ConfigSource) { s.Path = "web/../motd" },
		"empty segment":       func(s *resource.ConfigSource) { s.Path = "web//motd" },
		"control character":   func(s *resource.ConfigSource) { s.Path = "web\n/motd" },
		"long path":           func(s *resource.ConfigSource) { s.Path = strings.Repeat("a", 513) },
		"no repository":       func(s *resource.ConfigSource) { s.Repository = "" },
		"long repository":     func(s *resource.ConfigSource) { s.Repository = strings.Repeat("a", 513) },
		"token as user":       func(s *resource.ConfigSource) { s.Repository = "https://s3cret@git.example/ops.git" },
		"user and password":   func(s *resource.ConfigSource) { s.Repository = "https://ci:s3cret@git.example/ops.git" },
		"SSH user":            func(s *resource.ConfigSource) { s.Repository = "s3cret@git.example:ops.git" },
		"token in a query":    func(s *resource.ConfigSource) { s.Repository = "https://git.example/ops.git?token=s3cret" },
		"token in a fragment": func(s *resource.ConfigSource) { s.Repository = "https://git.example/ops.git#s3cret" },
		"unreadable URL":      func(s *resource.ConfigSource) { s.Repository = "https://s3cret:%zz@git.example" },
	}
	for name, change := range refused {
		source := valid
		change(&source)
		err := source.Validate()
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s = %v", name, err)
		} else if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: the error quotes the input: %v", name, err)
		}
	}
}
