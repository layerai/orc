// Package feed keeps a project's feeds pinned: it fetches their snapshots,
// applies each feed's on_change policy, and reads values out of a snapshot.
//
// A feed is an external source that changes on its own, such as a live-ops
// calendar or a list of trends. Builds never read the source directly: they
// read the snapshot pinned in orc.lock, so every machine builds from the same
// data and a change to it shows up as a diff. A feed's policy decides when a
// newer snapshot replaces the pinned one:
//
//   - pin: only when orc feed update asks for it.
//   - propose: plan, build and publish check for a newer snapshot and say so,
//     but keep the pinned one until orc feed update.
//   - follow: plan, build and publish take the newer snapshot.
//
// The engine fetches http(s):// and file:// sources itself; a feed plugin
// resolves any other scheme.
package feed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Policies.
const (
	Pin     = "pin"
	Propose = "propose"
	Follow  = "follow"
)

// Request asks a resolver for a feed's current snapshot.
type Request struct {
	// Feed is the feed's name; Source is its source URI.
	Feed   string `json:"feed"`
	Source string `json:"source"`

	// Previous is the hash of the pinned snapshot, if any, for a resolver
	// that can tell cheaply that nothing changed.
	Previous string `json:"previous,omitempty"`
}

// Resolver fetches a feed's current snapshot as JSON.
type Resolver interface {
	Resolve(ctx context.Context, req Request) (json.RawMessage, error)
}

// maxSnapshotBytes bounds a fetched snapshot. Snapshots live in orc.lock;
// a feed is facts and items, not media.
const maxSnapshotBytes = 8 << 20

// Core is the engine's own resolver, for http(s):// and file:// sources.
type Core struct {
	Client *http.Client

	// Dir resolves a relative file:// path: the directory of the file that
	// declares the feed.
	Dir func(feed string) string
}

// CoreSchemes are the schemes Core resolves.
var CoreSchemes = []string{"http", "https", "file"}

// Resolve fetches the source.
func (c Core) Resolve(ctx context.Context, req Request) (json.RawMessage, error) {
	scheme, rest, _ := strings.Cut(req.Source, "://")

	var data []byte
	var err error

	switch scheme {
	case "http", "https":
		data, err = c.get(ctx, req.Source)
	case "file":
		path := rest
		if !filepath.IsAbs(path) && c.Dir != nil {
			path = filepath.Join(c.Dir(req.Feed), path)
		}
		data, err = readLimited(path)
	default:
		return nil, fmt.Errorf("the engine does not resolve %s:// sources", scheme)
	}
	if err != nil {
		return nil, err
	}

	if !json.Valid(data) {
		return nil, fmt.Errorf("%s is not JSON", req.Source)
	}

	return data, nil
}

func (c Core) get(ctx context.Context, url string) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Accept", "application/json")

	client := c.Client
	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(r)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}

	return limited(resp.Body)
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return limited(f)
}

func limited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxSnapshotBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSnapshotBytes {
		return nil, fmt.Errorf("the snapshot is larger than %d MiB", maxSnapshotBytes>>20)
	}

	return data, nil
}

// Canonical returns data in a canonical JSON form, keys sorted and without
// insignificant whitespace, and the hash of that form. Two snapshots with the
// same content have the same hash however their source formats them.
func Canonical(data json.RawMessage) (json.RawMessage, string, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, "", err
	}

	out, err := json.Marshal(v)
	if err != nil {
		return nil, "", err
	}

	return out, Hash(out), nil
}

// Hash is the hash of canonical JSON.
func Hash(canonical []byte) string {
	sum := sha256.Sum256(canonical)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Select reads the value a reference points at in a snapshot: path walks
// object keys, then item picks the element of a list whose id is item.
// feed.liveops.end_date selects ["end_date"]; feed.trends#8a1f selects the
// item with id 8a1f.
func Select(data json.RawMessage, path []string, item string) (json.RawMessage, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}

	for i, key := range path {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s is not an object", describe(path[:i]))
		}
		if v, ok = obj[key]; !ok {
			return nil, fmt.Errorf("the snapshot has no %s", strings.Join(path[:i+1], "."))
		}
	}

	if item != "" {
		list, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("%s is not a list of items", describe(path))
		}

		found := false
		for _, el := range list {
			obj, ok := el.(map[string]any)
			if ok && fmt.Sprint(obj["id"]) == item {
				v, found = obj, true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("the snapshot has no item with id %s", item)
		}
	}

	return json.Marshal(v)
}

func describe(path []string) string {
	if len(path) == 0 {
		return "the snapshot"
	}

	return strings.Join(path, ".")
}

// Time reads a value as the moment it marks when something ends: an RFC
// 3339 time, or a date, which lasts until the end of that day in UTC.
func Time(value json.RawMessage) (time.Time, error) {
	t, date, err := parseTime(value)
	if err == nil && date {
		t = t.AddDate(0, 0, 1)
	}

	return t, err
}

// StartTime reads a value as the moment it marks when something begins: an
// RFC 3339 time, or a date, which begins at the start of that day in UTC.
func StartTime(value json.RawMessage) (time.Time, error) {
	t, _, err := parseTime(value)
	return t, err
}

// parseTime reads an RFC 3339 time or a date, and says which it was.
func parseTime(value json.RawMessage) (time.Time, bool, error) {
	var s string
	if err := json.Unmarshal(value, &s); err != nil {
		return time.Time{}, false, fmt.Errorf("%s is not a date", value)
	}

	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, false, nil
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t, true, nil
	}

	return time.Time{}, false, fmt.Errorf("%q is not a date (2027-01-06) or an RFC 3339 time", s)
}
