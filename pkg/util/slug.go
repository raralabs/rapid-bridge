package util

import (
	"regexp"
	"strings"
)

var slugPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidSlug reports whether s is safe to use as an application slug, bank slug
// or key version. These values become folder and file names under
// _rapid_bridge_data, so path separators and ".." are refused.
func ValidSlug(s string) bool {
	return slugPattern.MatchString(s) && !strings.Contains(s, "..")
}
