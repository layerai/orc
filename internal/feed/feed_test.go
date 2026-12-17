package feed

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCanonicalIgnoresFormatting(t *testing.T) {
	a, hashA, err := Canonical(json.RawMessage(`{"b": 1.50, "a": [1, 2]}`))
	if err != nil {
		t.Fatal(err)
	}
	b, hashB, err := Canonical(json.RawMessage("{\n  \"a\": [1,2],\n  \"b\": 1.50\n}"))
	if err != nil {
		t.Fatal(err)
	}

	if string(a) != `{"a":[1,2],"b":1.50}` || string(a) != string(b) || hashA != hashB {
		t.Errorf("canonical forms %s (%s) and %s (%s) differ", a, hashA, b, hashB)
	}
}

func TestSelect(t *testing.T) {
	data := json.RawMessage(`{"event": {"end": "2027-01-06"}, "trends": [{"id": "8a1f", "title": "Snow"}, {"id": 7, "title": "Ice"}]}`)

	for _, tc := range []struct {
		path []string
		item string
		want string
		err  string
	}{
		{path: []string{"event", "end"}, want: `"2027-01-06"`},
		{path: []string{"trends"}, item: "8a1f", want: `{"id":"8a1f","title":"Snow"}`},
		{path: []string{"trends"}, item: "7", want: `{"id":7,"title":"Ice"}`},
		{path: []string{"event", "start"}, err: "the snapshot has no event.start"},
		{path: []string{"event", "end", "day"}, err: "event.end is not an object"},
		{path: []string{"event"}, item: "x", err: "event is not a list of items"},
		{path: []string{"trends"}, item: "x", err: "no item with id x"},
	} {
		got, err := Select(data, tc.path, tc.item)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("Select(%v, %q) error = %v, want %q", tc.path, tc.item, err, tc.err)
			}
			continue
		}
		if err != nil || string(got) != tc.want {
			t.Errorf("Select(%v, %q) = %s, %v; want %s", tc.path, tc.item, got, err, tc.want)
		}
	}
}

func TestTime(t *testing.T) {
	if got, err := Time(json.RawMessage(`"2027-01-06"`)); err != nil || !got.Equal(time.Date(2027, 1, 7, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("a date lasts until the end of its day: %v, %v", got, err)
	}
	if got, err := Time(json.RawMessage(`"2027-01-06T18:00:00+01:00"`)); err != nil || !got.Equal(time.Date(2027, 1, 6, 17, 0, 0, 0, time.UTC)) {
		t.Errorf("an RFC 3339 time: %v, %v", got, err)
	}
	for _, bad := range []string{`"soon"`, `20270106`, `null`} {
		if _, err := Time(json.RawMessage(bad)); err == nil {
			t.Errorf("Time(%s) is not an error", bad)
		}
	}
}

func TestCoreResolvesHTTPAndFiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/events.json":
			_, _ = w.Write([]byte(`{"end_date": "2027-01-06"}`))
		case "/page":
			_, _ = w.Write([]byte(`<html></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "events.json"), []byte(`{"end_date": "2027-01-06"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	core := Core{Dir: func(string) string { return dir }}
	ctx := context.Background()

	for _, source := range []string{server.URL + "/events.json", "file://events.json", "file://" + filepath.Join(dir, "events.json")} {
		if data, err := core.Resolve(ctx, Request{Feed: "liveops", Source: source}); err != nil || !strings.Contains(string(data), "2027-01-06") {
			t.Errorf("Resolve(%s) = %s, %v", source, data, err)
		}
	}

	for source, want := range map[string]string{
		server.URL + "/missing": "404",
		server.URL + "/page":    "is not JSON",
		"layer://trends":        "does not resolve layer://",
	} {
		if _, err := core.Resolve(ctx, Request{Feed: "liveops", Source: source}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Resolve(%s) error = %v, want %q", source, err, want)
		}
	}
}
