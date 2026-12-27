// Package sdk is the Go SDK for writing ORC plugins.
//
// A plugin registers what it is and the handlers for the plugin types it
// implements; the SDK exports the functions orc calls, converts JSON, and
// reports errors in the protocol's format. Build a plugin with:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o plugin.wasm .
//
// A minimal generator:
//
//	func init() {
//		sdk.Register(sdk.Plugin{
//			Description: sdk.Description{
//				Name: "example", Version: "0.1.0", Types: []string{"generator"},
//				Generator:    &sdk.GeneratorInfo{Recipes: []string{"image.*"}},
//				Permissions: sdk.Permissions{Hosts: []string{"api.example.com"}},
//			},
//			Generator: exampleGenerator{},
//		})
//	}
//
//	func main() {}
//
// See docs/design/plugin-protocol.md in the orc repository.
package sdk

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/extism/go-pdk"
)

// ProtocolVersion is the plugin protocol this SDK speaks.
const ProtocolVersion = "orc-plugin/v1"

// ---- Registration ----

// Plugin is what a plugin registers: its description, and a handler for each
// plugin type it implements.
type Plugin struct {
	Description Description
	Generator   Generator
	Judge       Judge
	Publisher   Publisher
	Storage     Storage
	Feed        Feed
	Metrics     Metrics

	// Describe, when set, adjusts the description from the plugin's config
	// before orc sees it, for example to ask for the host of a server the
	// project configures. orc shows what it asks for at orc init, and asks
	// again when a config change asks for more.
	Describe func(*Description) error
}

var registered *Plugin

// Register sets the plugin's description and handlers. Call it once, from an
// init function in package main.
func Register(p Plugin) {
	if p.Description.Protocol == "" {
		p.Description.Protocol = ProtocolVersion
	}
	if _, ok := p.Generator.(Importer); ok && p.Description.Generator != nil {
		p.Description.Generator.Import = true
	}
	if _, ok := p.Storage.(MetricsKeeper); ok {
		if p.Description.Storage == nil {
			p.Description.Storage = &StorageInfo{}
		}
		p.Description.Storage.Metrics = true
	}

	registered = &p
}

// ---- Description ----

// Description is what the plugin tells orc about itself.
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

// GeneratorInfo lists the recipe patterns a generator handles, like image.*.
// Models optionally lists the models it serves, keyed by recipe pattern
// ({"image.*": ["flux-1.1-pro"]}), so orc validate can warn about a route
// that names a model the generator does not list.
//
// Annotations lists the domains of the asset annotations the generator reads,
// such as fal.ai for fal.ai/model. Requests carry only those, and only they
// make an asset stale when they change.
type GeneratorInfo struct {
	Recipes     []string            `json:"recipes"`
	Models      map[string][]string `json:"models,omitempty"`
	Annotations []string            `json:"annotations,omitempty"`

	// Import says the generator implements Importer, so a project can adopt
	// what it already made on its service. Register sets it for a Generator
	// that implements Importer.
	Import bool `json:"import,omitempty"`

	// Review says the generator runs reviews on its service: given a Request
	// with Review set, it reports its job Waiting until a person approves.
	// A project can ask for a review only of assets routed to one that does.
	Review bool `json:"review,omitempty"`
}

// JudgeInfo optionally lists the models a judge serves, so orc validate can
// warn when routes.judge names a model the judge does not list.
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

// Permissions are the hosts the plugin calls and the credentials it needs.
// The user approves them on orc init, and orc enforces them.
type Permissions struct {
	Hosts       []string     `json:"hosts,omitempty"`
	Credentials []Credential `json:"credentials,omitempty"`
}

// Credential is a secret orc adds to the plugin's requests, as a header or a
// query parameter. The plugin names it in HTTPRequest.Credential and never
// sees it.
type Credential struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`

	// Header defaults to Authorization, with the value "Bearer <secret>".
	Header string `json:"header,omitempty"`
	Prefix string `json:"prefix,omitempty"`

	// Query sends the secret as this URL query parameter instead of a
	// header, for a service that takes its key in the URL.
	Query string `json:"query,omitempty"`
}

// ---- Errors ----

// Error codes, shared with orc.
const (
	CodeInvalidInput = "invalid_input"
	CodeUnauthorized = "unauthorized"
	CodeForbidden    = "forbidden"
	CodeNotFound     = "not_found"
	CodeRateLimited  = "rate_limited"
	CodeUnavailable  = "unavailable"
	CodeTimeout      = "timeout"
	CodeRejected     = "rejected"
	CodeTooLarge     = "too_large"
	CodeInternal     = "internal"
)

// Error is an error orc understands. Return one from a handler to choose its
// code and whether orc retries; any other error is reported as internal.
type Error struct {
	Code         string `json:"code"`
	Message      string `json:"message"`
	Retryable    bool   `json:"retryable,omitempty"`
	RetryAfterMS int    `json:"retry_after_ms,omitempty"`

	// Resources are what the plugin made on its service before it failed,
	// for things in its request. orc keeps them and passes them back, so the
	// next call does not make them again. An orc that does not know this
	// field ignores it.
	Resources []Resource `json:"resources,omitempty"`
}

func (e *Error) Error() string {
	return e.Code + ": " + e.Message
}

// Errorf returns an Error with a code.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// RetryableErrorf returns an Error orc retries, after retryAfterMS when set.
func RetryableErrorf(code string, retryAfterMS int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...), Retryable: true, RetryAfterMS: retryAfterMS}
}

// ---- Exports ----

//go:wasmexport describe
func describe() int32 {
	if registered == nil {
		return fail(Errorf(CodeInternal, "the plugin did not call sdk.Register"))
	}

	d := registered.Description
	if registered.Describe != nil {
		d.Permissions.Hosts = slices.Clone(d.Permissions.Hosts)
		d.Permissions.Credentials = slices.Clone(d.Permissions.Credentials)
		if err := registered.Describe(&d); err != nil {
			return fail(err)
		}
	}

	return output(d)
}

// handle decodes the input into In, runs fn, and writes its result.
func handle[In, Out any](fn func(In) (Out, error)) int32 {
	var in In
	if err := pdk.InputJSON(&in); err != nil {
		return fail(Errorf(CodeInvalidInput, "decoding the input: %v", err))
	}

	out, err := fn(in)
	if err != nil {
		return fail(err)
	}

	return output(out)
}

func output(v any) int32 {
	if err := pdk.OutputJSON(v); err != nil {
		return fail(Errorf(CodeInternal, "encoding the output: %v", err))
	}

	return 0
}

func fail(err error) int32 {
	var e *Error
	if !errors.As(err, &e) {
		e = &Error{Code: CodeInternal, Message: err.Error()}
	}

	data, _ := json.Marshal(e)
	pdk.SetErrorString(string(data))

	return 1
}
