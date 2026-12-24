package server

import (
	"regexp"
	"strings"
)

var plainValue = regexp.MustCompile(`^[A-Za-z0-9_./:,=@*{}+-]([A-Za-z0-9 _./:,=@*{}+-]*[A-Za-z0-9_./:,=@*{}+-])?$`)

var (
	envEscape   = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	envUnescape = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\$`, `$`, `\n`, "\n", `\r`, "\r", `\t`, "\t")
)

// quoteEnv writes a value on one line so that Compose reads it back unchanged:
// without quotes it would replace $NAME and cut off a comment.
func quoteEnv(value string) string {
	switch {
	case value == "" || plainValue.MatchString(value):
		return value
	case !strings.ContainsAny(value, "'\\\n\r\t"):
		return "'" + value + "'"
	}

	return `"` + envEscape.Replace(value) + `"`
}

func unquoteEnv(text string) string {
	text = strings.TrimSpace(text)
	if len(text) < 2 || text[0] != text[len(text)-1] {
		return text
	}
	switch text[0] {
	case '\'':
		return text[1 : len(text)-1]
	case '"':
		return envUnescape.Replace(text[1 : len(text)-1])
	}

	return text
}

// readEnv reads the lines of a file that quoteEnv wrote.
func readEnv(data []byte, into map[string]string) {
	for _, line := range strings.Split(string(data), "\n") {
		if key, value, found := strings.Cut(strings.TrimSpace(line), "="); found && !strings.HasPrefix(key, "#") {
			into[key] = unquoteEnv(value)
		}
	}
}

// renderSettings puts the settings into server.env: a line that is there gets
// the new value, the others follow at the end.
func renderSettings(base string, settings map[string]string) string {
	left := map[string]string{}
	for name, value := range settings {
		left[name] = value
	}
	lines := strings.Split(strings.TrimSuffix(base, "\n"), "\n")
	for n, line := range lines {
		name, _, _ := strings.Cut(line, "=")
		if value, found := left[name]; found {
			lines[n] = name + "=" + quoteEnv(value)
			delete(left, name)
		}
	}
	if len(left) > 0 {
		lines = append(lines, "", "# Chosen when the server was set up.")
		for _, name := range sortedKeys(left) {
			lines = append(lines, name+"="+quoteEnv(left[name]))
		}
	}

	return strings.Join(lines, "\n") + "\n"
}
