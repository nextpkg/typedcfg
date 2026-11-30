package typedcfg

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// WithEnvExpansion controls expansion of ${NAME} and ${NAME:-default} in decoded
// string values and in numeric and boolean default tags before they are parsed.
// Use $${NAME} to emit a literal ${NAME}.
func WithEnvExpansion(enabled bool) Option { return func(o *options) { o.expandEnv = enabled } }

var nameRE = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

func expandEnvironment(s string) (string, error) {
	if !strings.Contains(s, "${") {
		return s, nil
	}
	var out strings.Builder
	for len(s) > 0 {
		idx := strings.Index(s, "${")
		if idx < 0 {
			out.WriteString(s)
			return out.String(), nil
		}
		// Escaped $${...} becomes literal ${...} without expanding this placeholder.
		if idx > 0 && s[idx-1] == '$' {
			out.WriteString(s[:idx-1])
			out.WriteString("${")
			s = s[idx+2:]
			continue
		}
		out.WriteString(s[:idx])
		tail := s[idx+2:]
		spec, rest, closed := strings.Cut(tail, "}")
		if !closed {
			return "", fmt.Errorf("invalid environment placeholder")
		}
		name, fallback, hasFallback := strings.Cut(spec, ":-")
		if !nameRE.MatchString(name) {
			return "", fmt.Errorf("invalid environment placeholder")
		}
		value, ok := os.LookupEnv(name)
		if !ok || value == "" {
			if hasFallback {
				value = fallback
			} else {
				return "", fmt.Errorf("empty or unset environment variable %s", name)
			}
		}
		out.WriteString(value)
		// Resume in the original template so a value containing ${...} stays literal.
		s = rest
	}
	return out.String(), nil
}
