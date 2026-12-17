package spec

import (
	"regexp"
	"strings"
)

var (
	annotationDomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	annotationName   = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]*[a-z0-9])?$`)
)

// ValidAnnotationDomain reports whether a domain can prefix annotation keys:
// a lowercase DNS name with at least one dot, like fal.ai.
func ValidAnnotationDomain(domain string) bool {
	return annotationDomain.MatchString(domain)
}

// AnnotationDomain splits an annotation key like fal.ai/model into its
// domain, reporting whether the key is well formed.
func AnnotationDomain(key string) (string, bool) {
	domain, name, ok := strings.Cut(key, "/")
	if !ok || !ValidAnnotationDomain(domain) || !annotationName.MatchString(name) {
		return "", false
	}

	return domain, true
}
