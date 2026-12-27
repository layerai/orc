// Package resource is how orc remembers what plugins make on their services.
//
// When a plugin makes something for a thing orc knows (a reference set for
// an entity, an uploaded file for a stored output), it reports the ID, and
// orc keeps it in the state under that thing and the plugin's name. Every
// later request carries the plugin's own IDs back to it. A plugin never has
// to find its resources again by a name or a key its service stores for it,
// so it works with any service that returns an ID.
package resource

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Resource is what a plugin made of one ORC thing. In a request it is the
// plugin's record for an input or a file, without Of. In a response it is a
// record the plugin reports, and Of names the thing: a node ID, such as
// entity.yeti, or a store reference, sha256:<hex>.
//
// Key is the plugin's own version of the thing, which orc keeps and never
// reads: a plugin that would now make the resource differently (the
// entity's images changed) compares keys and makes a new one.
//
// URL is where a person opens the resource on the plugin's service, such as
// a file or a generation run in the service's app. It is optional, and orc
// only keeps it to show it: Accept drops one that is not an https URL.
type Resource struct {
	Of  string `json:"of,omitempty"`
	Key string `json:"key,omitempty"`
	ID  string `json:"id"`
	URL string `json:"url,omitempty"`
}

// Book keeps resources by thing and plugin. The state is the book.
type Book interface {
	Resource(of, plugin string) (Resource, bool)
	Record(of, plugin string, r Resource)
	Forget(of, plugin string)
}

// Lookup returns a plugin's record for a thing, or nil.
func Lookup(book Book, of, plugin string) *Resource {
	if book == nil {
		return nil
	}

	r, ok := book.Resource(of, plugin)
	if !ok {
		return nil
	}

	return &r
}

// ID returns a plugin's ID for a thing, or "".
func ID(book Book, of, plugin string) string {
	if r := Lookup(book, of, plugin); r != nil {
		return r.ID
	}

	return ""
}

// Accept records what a plugin reports. A plugin may only report resources
// for things its request could name, so a mistake cannot write records about
// the rest of the project; anything else, or a record without an ID, is
// refused before any of it is recorded. Records are kept under the plugin's
// name, so a plugin only ever reads its own.
func Accept(book Book, plugin string, reported []Resource, allowed func(of string) bool) error {
	var refused []string
	for _, r := range reported {
		switch {
		case !allowed(r.Of):
			refused = append(refused, fmt.Sprintf("%q, which was not in its request", r.Of))
		case r.ID == "":
			refused = append(refused, fmt.Sprintf("%s without an ID", r.Of))
		}
	}
	if len(refused) > 0 {
		return fmt.Errorf("plugin %s reported resources for %s", plugin, strings.Join(refused, ", "))
	}

	if book == nil {
		return nil
	}
	for _, r := range reported {
		book.Record(r.Of, plugin, Resource{Key: r.Key, ID: r.ID, URL: SafeURL(r.URL)})
	}

	return nil
}

// FromError returns what a plugin reports with a failed call: what it made
// before the call failed. Recording it lets the next call use it again.
func FromError(err error) []Resource {
	var reporter interface{ MadeResources() []Resource }
	if !errors.As(err, &reporter) {
		return nil
	}

	return reporter.MadeResources()
}

// SafeURL returns u when it is an absolute https URL with a host, and ""
// otherwise, so a page that shows it as a link can never run a script or
// open a local file.
func SafeURL(u string) string {
	parsed, err := url.Parse(u)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return ""
	}

	return u
}

// IsRef reports whether a thing is a store reference, sha256:<64 hex>.
func IsRef(of string) bool {
	sum, ok := strings.CutPrefix(of, "sha256:")
	if !ok || len(sum) != 64 {
		return false
	}
	for _, c := range sum {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}

	return true
}

// For returns what a request about a node may report resources for: the
// node, the nodes it is made from, and stored files.
func For(node string, deps ...string) func(of string) bool {
	return func(of string) bool {
		if of == node || IsRef(of) {
			return true
		}
		for _, dep := range deps {
			if of == dep {
				return true
			}
		}

		return false
	}
}
