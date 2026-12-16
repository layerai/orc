// Package plugin runs ORC plugins: WebAssembly modules loaded with Extism on
// wazero, which reach the outside world only through orc's host functions.
// See docs/design/plugin-protocol.md.
package plugin

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ProtocolVersion is the plugin protocol this engine speaks.
const ProtocolVersion = "orc-plugin/v1"

// SupportedProtocols are the protocol versions this engine accepts.
var SupportedProtocols = []string{ProtocolVersion}

// Types are the plugin types a plugin may implement.
var Types = []string{"backend", "provider", "judge", "publisher", "feed", "results", "targets"}

// Description is what a plugin's describe function returns.
type Description struct {
	Protocol string   `json:"protocol"`
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Types    []string `json:"types"`

	Provider  *ProviderInfo  `json:"provider,omitempty"`
	Judge     *JudgeInfo     `json:"judge,omitempty"`
	Publisher *PublisherInfo `json:"publisher,omitempty"`
	Feed      *FeedInfo      `json:"feed,omitempty"`

	Permissions Permissions `json:"permissions"`

	// Config is a JSON Schema for the plugin's config block in project.yaml.
	Config map[string]any `json:"config,omitempty"`
}

// ProviderInfo lists the recipe patterns a provider handles and, optionally,
// the models it serves for them, keyed by recipe pattern like a route table.
type ProviderInfo struct {
	Recipes []string            `json:"recipes"`
	Models  map[string][]string `json:"models,omitempty"`
}

// JudgeInfo optionally lists the models a judge serves.
type JudgeInfo struct {
	Models []string `json:"models,omitempty"`
}

// PublisherInfo lists the target patterns a publisher ships to.
type PublisherInfo struct {
	Targets []string `json:"targets"`
}

// FeedInfo lists the URI schemes a feed plugin resolves.
type FeedInfo struct {
	Schemes []string `json:"schemes"`
}

// Permissions are what a plugin asks to reach. The user approves them once,
// orc.lock records them, and the host enforces them on every call.
type Permissions struct {
	Hosts       []string     `json:"hosts,omitempty"`
	Credentials []Credential `json:"credentials,omitempty"`
}

// Credential is a secret a plugin names but never sees: the host adds it to
// requests as a header.
type Credential struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`

	// Header defaults to Authorization, with the value "Bearer <secret>".
	Header string `json:"header,omitempty"`

	// Prefix goes before the secret in the header value.
	Prefix string `json:"prefix,omitempty"`
}

// HeaderValue returns the header name and value that carry the secret.
func (c Credential) HeaderValue(secret string) (string, string) {
	if c.Header == "" {
		return "Authorization", "Bearer " + secret
	}

	return c.Header, c.Prefix + secret
}

var (
	credentialName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	hostPattern    = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)
)

// Check reports problems with a description: an unsupported protocol, an
// unknown type, or malformed permissions.
func (d *Description) Check() error {
	var problems []string

	if !slices.Contains(SupportedProtocols, d.Protocol) {
		problems = append(problems, fmt.Sprintf("speaks protocol %q; this orc supports %s", d.Protocol, strings.Join(SupportedProtocols, ", ")))
	}

	for _, t := range d.Types {
		if !slices.Contains(Types, t) {
			problems = append(problems, fmt.Sprintf("unknown plugin type %q", t))
		}
	}

	if slices.Contains(d.Types, "provider") && (d.Provider == nil || len(d.Provider.Recipes) == 0) {
		problems = append(problems, "a provider must list the recipes it handles")
	}

	for _, host := range d.Permissions.Hosts {
		if !hostPattern.MatchString(host) {
			problems = append(problems, fmt.Sprintf("host %q must be a hostname, optionally starting with *.", host))
		}
	}

	seen := map[string]bool{}
	for _, c := range d.Permissions.Credentials {
		if !credentialName.MatchString(c.Name) {
			problems = append(problems, fmt.Sprintf("credential name %q must be lowercase letters, digits and _", c.Name))
		}
		if seen[c.Name] {
			problems = append(problems, fmt.Sprintf("credential %q is declared twice", c.Name))
		}
		seen[c.Name] = true
	}

	if len(problems) > 0 {
		return fmt.Errorf("invalid plugin description: %s", strings.Join(problems, "; "))
	}

	return nil
}

// Covers reports whether a permission set includes every host and credential
// of another: whether approving p also approves other.
func (p Permissions) Covers(other Permissions) bool {
	for _, host := range other.Hosts {
		if !slices.Contains(p.Hosts, host) {
			return false
		}
	}

	for _, c := range other.Credentials {
		if !slices.ContainsFunc(p.Credentials, func(have Credential) bool { return have == c }) {
			return false
		}
	}

	return true
}

// HostAllowed reports whether a hostname matches the approved hosts. A
// pattern *.example.com matches any subdomain of example.com, not the apex.
func (p Permissions) HostAllowed(hostname string) bool {
	hostname = strings.ToLower(hostname)

	for _, pattern := range p.Hosts {
		if suffix, ok := strings.CutPrefix(pattern, "*"); ok {
			if strings.HasSuffix(hostname, suffix) && len(hostname) > len(suffix) {
				return true
			}
			continue
		}

		if hostname == pattern {
			return true
		}
	}

	return false
}

// Credential returns the approved credential with a name.
func (p Permissions) Credential(name string) (Credential, bool) {
	for _, c := range p.Credentials {
		if c.Name == name {
			return c, true
		}
	}

	return Credential{}, false
}
