package report

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/layerai/orc/internal/storage"
)

// Server serves the report of a project as it changes: the page, and every
// file it shows, streamed from the project's storage, so it works with a
// remote store as well. The page asks every few seconds whether the project
// changed, and reloads when it did.
//
// It answers only requests addressed to the loopback interface, so a web
// page elsewhere cannot reach it by pointing a name at 127.0.0.1.
type Server struct {
	// Version returns where the project stands, cheaply: it changes when
	// the report would.
	Version func(ctx context.Context) (string, error)

	// Load gathers the report again, and returns the storage its outputs
	// are in.
	Load func(ctx context.Context) (*Report, storage.Storage, error)

	mu      sync.Mutex
	version string
	report  *Report
	store   storage.Storage
}

func (s *Server) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if !loopback(req.Host) {
		http.Error(w, "this server answers only on the loopback interface", http.StatusForbidden)
		return
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")

	switch req.URL.Path {
	case "/":
		s.page(w, req)
	case "/version":
		v, err := s.Version(req.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, v)
	case "/file":
		s.file(w, req)
	default:
		http.NotFound(w, req)
	}
}

// current returns the report, gathered again when the project changed.
func (s *Server) current(ctx context.Context) (*Report, storage.Storage, string, error) {
	v, err := s.Version(ctx)
	if err != nil {
		return nil, nil, "", err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.report == nil || v != s.version {
		r, store, err := s.Load(ctx)
		if err != nil {
			return nil, nil, "", err
		}
		s.report, s.store, s.version = r, store, v
	}

	return s.report, s.store, s.version, nil
}

func (s *Server) page(w http.ResponseWriter, req *http.Request) {
	r, _, v, err := s.current(req.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	h := HTML{Link: fileURL, Poll: "/version", Version: v}
	var buf bytes.Buffer
	if err := h.Write(&buf, r); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

// file serves one file the report shows, and nothing else: an input from
// the project, an output from the storage.
func (s *Server) file(w http.ResponseWriter, req *http.Request) {
	s.mu.Lock()
	r, store := s.report, s.store
	s.mu.Unlock()
	if r == nil {
		http.NotFound(w, req)
		return
	}

	f, ok := r.Files[req.URL.Query().Get("ref")]
	if !ok || f.Missing {
		http.NotFound(w, req)
		return
	}
	if f.MediaType != "" {
		w.Header().Set("Content-Type", f.MediaType)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")

	// A file on disk is served with ranges, so a video can seek.
	if f.Path != "" {
		http.ServeFile(w, req, f.Path)
		return
	}

	rc, err := store.Get(req.Context(), f.Ref)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = rc.Close() }()
	_, _ = io.Copy(w, rc)
}

func fileURL(f *File) string {
	return "/file?ref=" + url.QueryEscape(f.Ref)
}

func loopback(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}
