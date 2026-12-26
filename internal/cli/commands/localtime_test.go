package commands_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// local is an RFC 3339 time as the CLI shows it on this computer.
func local(at string) string {
	parsed, err := time.Parse(time.RFC3339, at)
	if err != nil {
		panic(err)
	}

	return parsed.Local().Format("2006-01-02 15:04")
}

// Every time for people is in the time zone of this computer; -o json keeps
// what the server sent.
func TestTimesAreLocal(t *testing.T) {
	zone := time.Local
	time.Local = time.FixedZone("test", 2*60*60)
	t.Cleanup(func() { time.Local = zone })

	server := schedulesServer(t)
	if got := scheduleCLI(t, server, "schedules"); !strings.Contains(got.stdout, "2026-12-04 05:00 ") || strings.Contains(got.stdout, "03:00") {
		t.Errorf("schedules = %+v", got)
	}
	if got := scheduleCLI(t, server, "schedules", "-o", "json"); !strings.Contains(got.stdout, `"2026-12-04T03:00:00Z"`) {
		t.Errorf("schedules -o json = %+v", got)
	}

	// No command writes a time in UTC or as the server sent it.
	raw := regexp.MustCompile(`\.UTC\(\)\.Format\(|\.Format\(time\.RFC`)
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if found := raw.FindString(string(source)); found != "" {
			t.Errorf("%s has %q: use shared.LocalTime for people", path, found)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
