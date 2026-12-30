package commands_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A message of the server that names a command names one that exists.
func TestCommandsNamedByTheServerExist(t *testing.T) {
	named := regexp.MustCompile(`machinarchy ([a-z][a-z-]*)(?: ([a-z][a-z-]+))?`)
	seen := map[string]string{}
	for _, root := range []string{"../../service", "../../domain", "../../transport"} {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			source, err := os.ReadFile(path) // #nosec G304 G122 -- the repository's own source
			if err != nil {
				return err
			}
			for _, line := range strings.Split(string(source), "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "//") || !strings.Contains(line, `"`) && !strings.Contains(line, "`") {
					continue
				}
				for _, found := range named.FindAllStringSubmatch(line, -1) {
					seen[strings.TrimSpace(found[1]+" "+found[2])] = path
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) == 0 {
		t.Fatal("no named commands found")
	}
	config := writeConfig(t, "http://127.0.0.1:1", "tok")
	help := func(words ...string) result {
		return execute(t, nil, "", append(append([]string{"--config", config}, words...), "--help")...)
	}
	for command, path := range seen {
		words := strings.Fields(command)
		if words[0] == "command" || words[0] == "uses" { // prose, not a command
			continue
		}
		got := help(words...)
		// Under a group, --help of a name it does not have shows the group.
		if len(words) == 2 && strings.Contains(help(words[0]).stdout, "machinarchy "+words[0]+" [command]") &&
			!strings.Contains(got.stdout, "machinarchy "+command) {
			t.Errorf("%s names \"machinarchy %s\", which %q does not have", path, command, words[0])
		} else if got.code != 0 {
			t.Errorf("%s names \"machinarchy %s\": %s", path, command, got.stderr)
		}
	}
}
