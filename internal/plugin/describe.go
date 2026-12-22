// Package plugin runs ORC plugins: WebAssembly modules loaded with Extism on
// wazero, which reach the outside world only through orc's host functions.
// See docs/design/plugin-protocol.md.
package plugin

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/layerai/orc/internal/spec"
)

// ProtocolVersion is the plugin protocol this engine speaks.
const ProtocolVersion = "orc-plugin/v1"

// SupportedProtocols are the protocol versions this engine accepts.
var SupportedProtocols = []string{ProtocolVersion}

// Types are the plugin types a plugin may implement.
var Types = []string{"storage", "generator", "judge", "publisher", "feed", "metrics", "targets"}

// renamedTypes maps plugin types orc has renamed to their new names, so a
// plugin built for an older release fails with a reason.
var renamedTypes = map[string]string{"provider": "generator", "backend": "storage", "results": "metrics"}

// Description is what a plugin's describe function returns.
type Description struct {
	Protocol string   `json:"protocol"`
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Types    []string `json:"types"`

	Generator *GeneratorInfo `json:"generator,omitempty"`
	Judge     *JudgeInfo     `json:"judge,omitempty"`
	Publisher *PublisherInfo `json:"publisher,omitempty"`
	Feed      *FeedInfo      `json:"feed,omitempty"`
	Metrics   *MetricsInfo   `json:"metrics,omitempty"`
	Storage   *StorageInfo   `json:"storage,omitempty"`

	Permissions Permissions `json:"permissions"`

	// Config is a JSON Schema for the plugin's config block in project.yaml.
	Config map[string]any `json:"config,omitempty"`
}

// GeneratorInfo lists the recipe patterns a generator handles and, optionally,
// the models it serves for them, keyed by recipe pattern like a route table.
// Annotations names the domains of the asset annotations it reads (fal.ai
// for fal.ai/model); a node's hash covers only those.
type GeneratorInfo struct {
	Recipes     []string            `json:"recipes"`
	Models      map[string][]string `json:"models,omitempty"`
	Annotations []string            `json:"annotations,omitempty"`

	// Import says the generator implements generator_import, so assets
	// routed to it can be imported.
	Import bool `json:"import,omitempty"`

	// Review says the generator runs reviews on its service: given a request
	// with review set, it reports its job waiting until a person approves.
	Review bool `json:"review,omitempty"`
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

// MetricsInfo describes a metrics plugin: how many days its numbers take to
// settle, so each import fetches those days again, and the metrics of its
// own that cannot be summed across rows.
type MetricsInfo struct {
	SettleDays int                   `json:"settle_days,omitempty"`
	Custom     map[string]MetricInfo `json:"custom,omitempty"`
}

// MetricInfo describes a metric outside the standard vocabulary.
type MetricInfo struct {
	// Additive is false for a metric that cannot be summed, such as a rate.
	Additive bool `json:"additive"`
}

// StorageInfo describes a storage plugin. Metrics says it keeps metrics
// itself, with storage_metrics_import and storage_metrics_query.
type StorageInfo struct {
	Metrics bool `json:"metrics,omitempty"`
}

// Permissions are what a plugin asks to reach. The user approves them once,
// orc.lock records them, and the host enforces them on every call.
type Permissions struct {
	Hosts       []string     `json:"hosts,omitempty"`
	Credentials []Credential `json:"credentials,omitempty"`
}

// Credential is a secret a plugin names but never sees: the host adds it to
// requests as a header, or as a query parameter for a service that takes its
// key in the URL.
type Credential struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`

	// Header defaults to Authorization, with the value "Bearer <secret>".
	Header string `json:"header,omitempty"`

	// Prefix goes before the secret in the header value.
	Prefix string `json:"prefix,omitempty"`

	// Query, when set, names the URL query parameter that carries the secret,
	// in place of a header.
	Query string `json:"query,omitempty"`
}

// Carrier says how the host sends the secret, for the user approving it.
func (c Credential) Carrier() string {
	if c.Query != "" {
		return "the query parameter " + c.Query
	}

	header, _ := c.HeaderValue("")

	return "the " + header + " header"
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
	queryParameter = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	hostPattern    = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)
)

// annotationDomains returns the annotation domains a generator reads, sorted.
func (d *Description) annotationDomains() []string {
	if d.Generator == nil || len(d.Generator.Annotations) == 0 {
		return nil
	}

	domains := slices.Clone(d.Generator.Annotations)
	slices.Sort(domains)

	return slices.Compact(domains)
}

// Check reports problems with a description: an unsupported protocol, an
// unknown type, or malformed permissions.
func (d *Description) Check() error {
	var problems []string

	if !slices.Contains(SupportedProtocols, d.Protocol) {
		problems = append(problems, fmt.Sprintf("speaks protocol %q; this orc supports %s", d.Protocol, strings.Join(SupportedProtocols, ", ")))
	}

	for _, t := range d.Types {
		if to, ok := renamedTypes[t]; ok {
			problems = append(problems, fmt.Sprintf("plugin type %q was renamed to %q: upgrade the plugin to a release built for this orc", t, to))
		} else if !slices.Contains(Types, t) {
			problems = append(problems, fmt.Sprintf("unknown plugin type %q", t))
		}
	}

	if slices.Contains(d.Types, "generator") && (d.Generator == nil || len(d.Generator.Recipes) == 0) {
		problems = append(problems, "a generator must list the recipes it handles")
	}

	if m := d.Metrics; m != nil && m.SettleDays < 0 {
		problems = append(problems, fmt.Sprintf("metrics.settle_days must not be negative, got %d", m.SettleDays))
	}
	if d.Storage != nil && d.Storage.Metrics && !slices.Contains(d.Types, "storage") {
		problems = append(problems, "storage.metrics is set, but the plugin is not a storage plugin")
	}

	if d.Generator != nil {
		for _, domain := range d.Generator.Annotations {
			if !spec.ValidAnnotationDomain(domain) {
				problems = append(problems, fmt.Sprintf("annotation domain %q must be a lowercase DNS name, like fal.ai", domain))
			}
		}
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
		if c.Query != "" && (c.Header != "" || c.Prefix != "") {
			problems = append(problems, fmt.Sprintf("credential %q sets both a query parameter and a header", c.Name))
		}
		if c.Query != "" && !queryParameter.MatchString(c.Query) {
			problems = append(problems, fmt.Sprintf("credential %q: query parameter %q must be letters, digits, _, . and -", c.Name, c.Query))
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
