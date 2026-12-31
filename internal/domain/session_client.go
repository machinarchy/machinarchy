package domain

import "strings"

// ClientName says in a few fixed words what a User-Agent header stands for:
// "Firefox on macOS", "CLI on Linux". The header comes from the client, so
// nothing of it is repeated, and it proves nothing.
func ClientName(userAgent string) string {
	name, system := "", ""
	switch {
	case strings.HasPrefix(userAgent, "machinarchy-cli/"):
		name = "CLI"
		system = firstNamed(userAgent, [][2]string{{"(darwin/", "macOS"}, {"(linux/", "Linux"}, {"(windows/", "Windows"}})
	case strings.HasPrefix(userAgent, "Mozilla/"):
		// The order counts: each browser also names those it is like.
		name = firstNamed(userAgent, [][2]string{{"Edg", "Edge"}, {"OPR/", "Opera"}, {"FxiOS/", "Firefox"}, {"Firefox/", "Firefox"},
			{"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}})
		if name == "" {
			name = "A browser"
		}
		system = firstNamed(userAgent, [][2]string{{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"CrOS", "ChromeOS"},
			{"Windows", "Windows"}, {"Macintosh", "macOS"}, {"Linux", "Linux"}})
	default:
		return "Another program"
	}
	if system == "" {
		return name
	}
	return name + " on " + system
}

func firstNamed(text string, names [][2]string) string {
	for _, n := range names {
		if strings.Contains(text, n[0]) {
			return n[1]
		}
	}
	return ""
}
