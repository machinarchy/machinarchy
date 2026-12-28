package importfile

import (
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

var (
	dnsName     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	fingerprint = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}=?$`)
	// plainName is a host name, with * and ?, that a selector can hold.
	plainName = regexp.MustCompile(`^[^\s,()=!'"]+$`)
)

// Address completes HOST or HOST:PORT to HOST:PORT as `hosts add` does.
func Address(address string) (string, bool) {
	host, port := address, "22"
	if strings.HasPrefix(address, "[") {
		end := strings.Index(address, "]")
		if end < 0 {
			return "", false
		}
		host = address[1:end]
		if ip := net.ParseIP(host); ip == nil || ip.To4() != nil {
			return "", false
		}
		if rest := address[end+1:]; rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return "", false
			}
			port = rest[1:]
		}
	} else {
		if strings.Count(address, ":") == 1 {
			host, port, _ = strings.Cut(address, ":")
		}
		if !dnsName.MatchString(host) || len(host) > 253 {
			return "", false
		}
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 || strconv.Itoa(number) != port {
		return "", false
	}
	return net.JoinHostPort(host, port), true
}

// Targets is what `--on` takes: all, names with * and ?, or tags. Exactly one
// of them is set.
type Targets struct {
	All   bool
	Names []string
	Terms []string
}

// ParseTargets reads the text of `targets`. The problem is "" when it is right.
func ParseTargets(text string) (Targets, string) {
	var out Targets
	terms, ok := splitTerms(text)
	if !ok {
		return out, "a bracket or a comma is wrong here. Examples: tier=web · region in (eu,us) · web-01,web-02 · all"
	}
	for _, term := range terms {
		switch {
		case isTerm(term):
			out.Terms = append(out.Terms, term)
		case term == "all":
			out.All = true
		case !plainName.MatchString(term):
			return out, "\"" + shown(term) + "\" is not the name of a host and not a tag. Examples: tier=web · web-01,web-02 · all"
		case !slices.ContainsFunc(out.Names, func(have string) bool { return strings.EqualFold(have, term) }):
			if len(out.Names) == domain.MaxSelectorValues {
				return out, "at most " + strconv.Itoa(domain.MaxSelectorValues) + " names; use a tag for more hosts"
			}
			out.Names = append(out.Names, term)
		}
	}
	switch {
	case out.All && len(terms) > 1:
		return out, "\"all\" stands alone"
	case len(out.Names) > 0 && len(out.Terms) > 0:
		return out, "use names of hosts (web-01,web-02) or tags (tier=web), not both; take hosts out with  except"
	}
	if len(out.Terms) > 0 {
		selector, err := domain.ParseSelector(strings.Join(out.Terms, ","))
		if err == nil {
			err = resource.ValidateHostSelector(selector)
		}
		if err != nil {
			return out, Plain(err)
		}
		if slices.ContainsFunc(selector.Keys(), func(key string) bool { return strings.EqualFold(key, "environment") }) {
			return out, "the environment stands in  env:, not here"
		}
	}
	return out, ""
}

// Rule is the target rule that reaches these hosts of one environment, now and
// later. The environment always stands in the selector, so a host that moves
// away is no longer reached.
func Rule(env string, targets Targets, except []string) domain.TargetRule {
	terms := []string{"environment=" + env}
	terms = append(terms, targets.Terms...)
	if len(targets.Names) > 0 {
		terms = append(terms, nameTerm("=", "in", targets.Names))
	}
	if len(except) > 0 {
		terms = append(terms, nameTerm("!=", "notin", except))
	}
	return domain.TargetRule{Selector: strings.Join(terms, ",")}
}

func nameTerm(one, many string, names []string) string {
	if len(names) == 1 {
		return "name" + one + names[0]
	}
	return "name " + many + " (" + strings.Join(names, ",") + ")"
}

// splitTerms cuts at the commas outside parentheses.
func splitTerms(text string) ([]string, bool) {
	var terms []string
	depth, start := 0, 0
	for i, c := range text + "," {
		switch {
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth < 0 {
				return nil, false
			}
		case c == ',' && (depth == 0 || i == len(text)):
			term := strings.TrimSpace(text[start:i])
			if term == "" || depth != 0 {
				return nil, false
			}
			terms = append(terms, term)
			start = i + 1
		}
	}
	return terms, true
}

// isTerm reports whether a term tests a tag rather than naming a host.
func isTerm(term string) bool {
	words := strings.Fields(term)
	return strings.ContainsAny(term, "=!()") || len(words) >= 2 && (strings.EqualFold(words[1], "in") || strings.EqualFold(words[1], "notin"))
}

// ReadRule is the reverse of Rule: what a selector says in the words of a
// file. ok is false for a rule that a file cannot say.
func ReadRule(rule domain.TargetRule) (env string, targets Targets, except []string, ok bool) {
	terms, right := splitTerms(rule.Selector)
	if !right || len(terms) == 0 {
		return "", targets, nil, false
	}
	for _, term := range terms {
		selector, err := domain.ParseSelector(term)
		if err != nil {
			return "", targets, nil, false
		}
		switch key := selector.Keys()[0]; {
		case key == "environment":
			value := selector.Only("environment")
			if value == "" || env != "" && !strings.EqualFold(env, value) {
				return "", targets, nil, false
			}
			env = value
		case key == "name" && len(targets.Names) == 0 && names(term, "=", " in ") != nil:
			targets.Names = names(term, "=", " in ")
		case key == "name" && except == nil && names(term, "!=", " notin ") != nil:
			except = names(term, "!=", " notin ")
		default:
			targets.Terms = append(targets.Terms, term)
		}
	}
	if len(targets.Terms) > 0 && len(targets.Names) > 0 {
		return "", targets, nil, false
	}
	targets.All = len(targets.Terms) == 0 && len(targets.Names) == 0
	return env, targets, except, env != ""
}

// names reads the forms that nameTerm writes; nil for any other.
func names(term, one, many string) []string {
	var out []string
	if value, ok := strings.CutPrefix(term, "name"+one); ok {
		out = []string{value}
	} else if list, ok := strings.CutPrefix(term, "name"+many+"("); ok && strings.HasSuffix(list, ")") {
		for name := range strings.SplitSeq(strings.TrimSuffix(list, ")"), ",") {
			out = append(out, strings.TrimSpace(name))
		}
	}
	for _, name := range out {
		if !plainName.MatchString(name) {
			return nil
		}
	}
	return out
}
