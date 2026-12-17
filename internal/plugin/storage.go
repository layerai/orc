package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/layerai/orc/internal/resource"
	"github.com/layerai/orc/internal/storage"
)

// storedFile describes a file a storage plugin holds. ID is the plugin's own ID
// for it, which orc keeps in the state and passes back.
type storedFile struct {
	Ref       string `json:"ref"`
	Size      int64  `json:"size,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	ID        string `json:"id,omitempty"`
}

// transfer is a request orc makes for a storage plugin, with a file as the
// body or as what comes back.
type transfer struct {
	URL        string            `json:"url"`
	Method     string            `json:"method,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Credential string            `json:"credential,omitempty"`

	// ID is the plugin's ID for an uploaded file, which orc records once the
	// upload succeeds.
	ID string `json:"id,omitempty"`
}

type storageHasRequest struct {
	Files []storedFile `json:"files"`
}

type storageHasResponse struct {
	Files []storedFile `json:"files"`
}

type storageGetRequest struct {
	Ref string `json:"ref"`
	ID  string `json:"id,omitempty"`
}

// Storage returns a storage.Storage that stores outputs with this plugin's
// storage_* functions. Everything it puts or gets is also kept in cache, the
// local store, so a file is downloaded once per machine and a file this
// process uploaded can be read back before the storage lists it. It fails
// when the plugin does not say it is a storage plugin.
//
// The plugin's ID for each file it stores is kept in book, the state, under
// the file's ref, and passed back on every later call, so the plugin never
// has to find a file by its hash on its service.
func (l *Loaded) Storage(cache *storage.Local, book resource.Book) (storage.Storage, error) {
	if !slices.Contains(l.Description.Types, "storage") {
		return nil, fmt.Errorf("plugin %s is not a storage plugin", l.Name)
	}

	return &pluginStorage{p: l.Plugin, cache: cache, book: book, held: map[string]storedFile{}}, nil
}

type pluginStorage struct {
	p     *Plugin
	cache *storage.Local
	book  resource.Book

	// held remembers files the storage is known to hold, from this process's
	// uploads and lookups.
	mu   sync.Mutex
	held map[string]storedFile
}

// Put stores the content in the cache, then uploads it unless the storage
// already holds it.
func (b *pluginStorage) Put(ctx context.Context, content io.Reader) (string, error) {
	ref, err := b.cache.Put(ctx, content)
	if err != nil {
		return "", err
	}

	if _, ok, err := b.stat(ctx, ref); err != nil || ok {
		return ref, err
	}

	size, err := b.cache.Size(ctx, ref)
	if err != nil {
		return "", err
	}
	mediaType, err := b.sniff(ctx, ref)
	if err != nil {
		return "", err
	}
	file := storedFile{Ref: ref, Size: size, MediaType: mediaType}

	var t transfer
	if err := b.p.Call(ctx, "storage_put_url", file, &t); err != nil {
		return "", err
	}
	if t.Method == "" {
		t.Method = http.MethodPut
	}

	body, err := b.cache.Get(ctx, ref)
	if err != nil {
		return "", err
	}
	defer func() { _ = body.Close() }()

	if err := b.transfer(ctx, "upload", ref, t, sizedBody{Reader: body, size: size}, nil); err != nil {
		return "", err
	}

	if t.ID != "" {
		file.ID = t.ID
		if b.book != nil {
			b.book.Record(ref, b.p.name, resource.Resource{ID: t.ID})
		}
	}
	b.remember(file)

	return ref, nil
}

// Get reads the cache, downloading into it what is not there yet.
func (b *pluginStorage) Get(ctx context.Context, ref string) (io.ReadCloser, error) {
	cached, err := b.cache.Has(ctx, ref)
	if err != nil {
		return nil, err
	}

	if !cached {
		var t transfer
		if err := b.p.Call(ctx, "storage_get_url", storageGetRequest{Ref: ref, ID: resource.ID(b.book, ref, b.p.name)}, &t); err != nil {
			return nil, err
		}
		t.Method = http.MethodGet

		err := b.transfer(ctx, "download", ref, t, nil, func(body io.Reader) error {
			got, err := b.cache.Put(ctx, body)
			if err != nil {
				return err
			}
			if got != ref {
				return fmt.Errorf("plugin %s served %s for %s", b.p.name, got, ref)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	return b.cache.Get(ctx, ref)
}

// Has reports whether the storage holds a file. A copy only in the cache
// does not count: someone else building against the storage could not get it.
func (b *pluginStorage) Has(ctx context.Context, ref string) (bool, error) {
	if _, err := b.cache.Has(ctx, ref); err != nil {
		return false, err
	}

	_, ok, err := b.stat(ctx, ref)

	return ok, err
}

func (b *pluginStorage) Size(ctx context.Context, ref string) (int64, error) {
	if cached, err := b.cache.Has(ctx, ref); err != nil || cached {
		if err != nil {
			return 0, err
		}
		return b.cache.Size(ctx, ref)
	}

	f, ok, err := b.stat(ctx, ref)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("%s is not in the storage of plugin %s", ref, b.p.name)
	}

	return f.Size, nil
}

// stat describes a file the storage holds, asking the plugin about one this
// process has not seen, with the plugin's ID for it when orc has one. A file
// the plugin says it no longer has loses its ID, and the next Put uploads it
// again.
func (b *pluginStorage) stat(ctx context.Context, ref string) (storedFile, bool, error) {
	b.mu.Lock()
	f, ok := b.held[ref]
	b.mu.Unlock()
	if ok {
		return f, true, nil
	}

	id := resource.ID(b.book, ref, b.p.name)

	var resp storageHasResponse
	if err := b.p.Call(ctx, "storage_has", storageHasRequest{Files: []storedFile{{Ref: ref, ID: id}}}, &resp); err != nil {
		return storedFile{}, false, err
	}

	for _, f := range resp.Files {
		if f.Ref == ref {
			switch {
			case f.ID == "":
				f.ID = id
			case f.ID != id && b.book != nil:
				b.book.Record(ref, b.p.name, resource.Resource{ID: f.ID})
			}
			b.remember(f)
			return f, true, nil
		}
	}

	if id != "" && b.book != nil {
		b.book.Forget(ref, b.p.name)
	}

	return storedFile{}, false, nil
}

func (b *pluginStorage) remember(f storedFile) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.held[f.Ref] = f
}

// sniff names a cached file's media type from its first bytes.
func (b *pluginStorage) sniff(ctx context.Context, ref string) (string, error) {
	content, err := b.cache.Get(ctx, ref)
	if err != nil {
		return "", err
	}
	defer func() { _ = content.Close() }()

	head := make([]byte, 512)
	n, err := io.ReadFull(content, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}

	mediaType, _, _ := strings.Cut(http.DetectContentType(head[:n]), ";")

	return mediaType, nil
}

// transfer makes a request the plugin described, under its approved hosts
// and credentials, and hands a successful response's body to read.
func (b *pluginStorage) transfer(ctx context.Context, what, ref string, t transfer, body io.Reader, read func(io.Reader) error) error {
	fail := func(err *Error) error {
		err.Message = fmt.Sprintf("%s of %s: %s", what, ref, err.Message)
		return &CallError{Plugin: b.p.name, Function: "storage " + what, Err: err}
	}

	resp, herr := b.p.host.do(ctx, t.Method, t.URL, t.Headers, t.Credential, body)
	if herr != nil {
		return fail(herr)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fail(statusError(resp.StatusCode))
	}

	if read == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}

	return read(resp.Body)
}
