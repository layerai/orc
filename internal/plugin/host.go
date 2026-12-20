package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strings"

	extism "github.com/extism/go-sdk"

	"github.com/layerai/orc/internal/storage"
)

// MaxHTTPResponseBytes caps a response orc_http returns into plugin memory.
// Larger content belongs in the store, through orc_store_fetch.
const MaxHTTPResponseBytes = 8 << 20

// MaxStoreBytes caps a file orc_store_read returns into plugin memory and one
// orc_store_put stores: enough for a large image, which a plugin may need to
// read whole to work on it.
const MaxStoreBytes = 64 << 20

// ---- Wire types ----

// httpRequest is orc_http's input.
type httpRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`

	// Body is sent as is; BodyRef streams a stored output as the body instead.
	Body    []byte `json:"body,omitempty"`
	BodyRef string `json:"body_ref,omitempty"`

	// Multipart sends a multipart/form-data body instead, streaming its
	// files from the store, for upload APIs that take forms.
	Multipart *multipartBody `json:"multipart,omitempty"`

	// Credential names an approved credential the host adds to the request.
	Credential string `json:"credential,omitempty"`
}

// httpResponse is orc_http's output.
type httpResponse struct {
	Status  int               `json:"status,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"`
	Error   *Error            `json:"error,omitempty"`
}

// storeFetchRequest is orc_store_fetch's input.
type storeFetchRequest struct {
	URL        string            `json:"url"`
	Headers    map[string]string `json:"headers,omitempty"`
	Credential string            `json:"credential,omitempty"`
}

// storeFetchResponse is orc_store_fetch's output.
type storeFetchResponse struct {
	Ref       string `json:"ref,omitempty"`
	Size      int64  `json:"size,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	Error     *Error `json:"error,omitempty"`
}

// storeReadRequest is orc_store_read's input.
type storeReadRequest struct {
	Ref string `json:"ref"`
}

// storeReadResponse is orc_store_read's output.
type storeReadResponse struct {
	Data  []byte `json:"data,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Error *Error `json:"error,omitempty"`
}

// storePutRequest is orc_store_put's input.
type storePutRequest struct {
	Data []byte `json:"data"`
}

// storePutResponse is orc_store_put's output.
type storePutResponse struct {
	Ref   string `json:"ref,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Error *Error `json:"error,omitempty"`
}

// logRequest is orc_log's input.
type logRequest struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

// ---- Registration ----

// hostFunctions serves one plugin's host calls under its approved permissions.
// A failure is returned to the plugin as a JSON error, never as a trap, so the
// plugin can decide what to do about it.
type hostFunctions struct {
	name        string
	permissions Permissions
	host        *Host
}

func (h *hostFunctions) functions() []extism.HostFunction {
	ptr := []extism.ValueType{extism.ValueTypePTR}

	return []extism.HostFunction{
		extism.NewHostFunctionWithStack("orc_http", h.jsonCall(h.http), ptr, ptr),
		extism.NewHostFunctionWithStack("orc_store_fetch", h.jsonCall(h.storeFetch), ptr, ptr),
		extism.NewHostFunctionWithStack("orc_store_read", h.jsonCall(h.storeRead), ptr, ptr),
		extism.NewHostFunctionWithStack("orc_store_put", h.jsonCall(h.storePut), ptr, ptr),
		extism.NewHostFunctionWithStack("orc_log", h.log, ptr, nil),
	}
}

// jsonCall adapts a JSON-in, JSON-out handler to Extism's calling convention.
func (h *hostFunctions) jsonCall(handle func(ctx context.Context, input []byte) any) extism.HostFunctionStackCallback {
	return func(ctx context.Context, p *extism.CurrentPlugin, stack []uint64) {
		input, err := p.ReadBytes(stack[0])

		var result any
		if err != nil {
			result = httpResponse{Error: &Error{Code: CodeInvalidInput, Message: "reading the request: " + err.Error()}}
		} else {
			result = handle(ctx, input)
		}

		out, _ := json.Marshal(result)
		offset, err := p.WriteBytes(out)
		if err != nil {
			offset = 0
		}
		stack[0] = offset
	}
}

// ---- orc_http ----

func (h *hostFunctions) http(ctx context.Context, input []byte) any {
	var req httpRequest
	if err := json.Unmarshal(input, &req); err != nil {
		return httpResponse{Error: &Error{Code: CodeInvalidInput, Message: err.Error()}}
	}

	set := 0
	for _, given := range []bool{len(req.Body) > 0, req.BodyRef != "", req.Multipart != nil} {
		if given {
			set++
		}
	}
	if set > 1 {
		return httpResponse{Error: &Error{Code: CodeInvalidInput, Message: "send one of body, body_ref and multipart"}}
	}

	var body io.Reader
	switch {
	case req.Multipart != nil:
		form, contentType, closeAll, herr := h.multipart(ctx, req.Multipart)
		if herr != nil {
			return httpResponse{Error: herr}
		}
		defer closeAll()

		if req.Headers == nil {
			req.Headers = map[string]string{}
		}
		req.Headers["Content-Type"] = contentType
		body = form
	case req.BodyRef != "":
		stored, err := h.host.Storage.Get(ctx, req.BodyRef)
		if err != nil {
			return httpResponse{Error: &Error{Code: CodeNotFound, Message: fmt.Sprintf("body_ref %s: %v", req.BodyRef, err)}}
		}
		defer func() { _ = stored.Close() }()

		size, err := h.host.Storage.Size(ctx, req.BodyRef)
		if err != nil {
			return httpResponse{Error: &Error{Code: CodeNotFound, Message: fmt.Sprintf("body_ref %s: %v", req.BodyRef, err)}}
		}
		body = sizedBody{Reader: stored, size: size}
	case len(req.Body) > 0:
		body = bytes.NewReader(req.Body)
	}

	resp, herr := h.do(ctx, req.Method, req.URL, req.Headers, req.Credential, body)
	if herr != nil {
		return httpResponse{Error: herr}
	}
	defer func() { _ = resp.Body.Close() }()

	content, err := io.ReadAll(io.LimitReader(resp.Body, MaxHTTPResponseBytes+1))
	if err != nil {
		return httpResponse{Error: &Error{Code: CodeUnavailable, Message: err.Error(), Retryable: true}}
	}
	if len(content) > MaxHTTPResponseBytes {
		return httpResponse{Error: &Error{Code: CodeTooLarge, Message: fmt.Sprintf("the response is over %d bytes; use orc_store_fetch for large content", MaxHTTPResponseBytes)}}
	}

	return httpResponse{Status: resp.StatusCode, Headers: flatten(resp.Header), Body: content}
}

// multipartBody is a multipart/form-data body: text fields, then files from
// the store.
type multipartBody struct {
	Fields map[string]string `json:"fields,omitempty"`
	Files  []multipartFile   `json:"files,omitempty"`
}

// multipartFile is one stored file in a form.
type multipartFile struct {
	Field     string `json:"field"`
	Filename  string `json:"filename"`
	Ref       string `json:"ref"`
	MediaType string `json:"media_type,omitempty"`
}

// multipart assembles a form whose length is known up front: the framing is
// written to memory and the files are streamed from the store between it.
func (h *hostFunctions) multipart(ctx context.Context, form *multipartBody) (sizedBody, string, func(), *Error) {
	var (
		parts  []io.Reader
		size   int64
		opened []io.Closer
		frame  bytes.Buffer
	)
	closeAll := func() {
		for _, c := range opened {
			_ = c.Close()
		}
	}

	w := multipart.NewWriter(&frame)
	flush := func() {
		if frame.Len() > 0 {
			chunk := bytes.Clone(frame.Bytes())
			parts = append(parts, bytes.NewReader(chunk))
			size += int64(len(chunk))
			frame.Reset()
		}
	}

	keys := make([]string, 0, len(form.Fields))
	for key := range form.Fields {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if err := w.WriteField(key, form.Fields[key]); err != nil {
			return sizedBody{}, "", closeAll, &Error{Code: CodeInvalidInput, Message: err.Error()}
		}
	}

	for _, file := range form.Files {
		if file.Field == "" || file.Ref == "" {
			closeAll()
			return sizedBody{}, "", func() {}, &Error{Code: CodeInvalidInput, Message: "a multipart file needs a field and a ref"}
		}

		fileSize, err := h.host.Storage.Size(ctx, file.Ref)
		if err != nil {
			closeAll()
			return sizedBody{}, "", func() {}, &Error{Code: CodeNotFound, Message: fmt.Sprintf("multipart file %s: %v", file.Ref, err)}
		}
		stored, err := h.host.Storage.Get(ctx, file.Ref)
		if err != nil {
			closeAll()
			return sizedBody{}, "", func() {}, &Error{Code: CodeNotFound, Message: fmt.Sprintf("multipart file %s: %v", file.Ref, err)}
		}
		opened = append(opened, stored)

		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, file.Field, file.Filename))
		mediaType := file.MediaType
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		header.Set("Content-Type", mediaType)
		if _, err := w.CreatePart(header); err != nil {
			closeAll()
			return sizedBody{}, "", func() {}, &Error{Code: CodeInternal, Message: err.Error()}
		}

		flush()
		parts = append(parts, stored)
		size += fileSize
	}

	if err := w.Close(); err != nil {
		closeAll()
		return sizedBody{}, "", func() {}, &Error{Code: CodeInternal, Message: err.Error()}
	}
	flush()

	return sizedBody{Reader: io.MultiReader(parts...), size: size}, w.FormDataContentType(), closeAll, nil
}

// ---- orc_store_fetch ----

func (h *hostFunctions) storeFetch(ctx context.Context, input []byte) any {
	var req storeFetchRequest
	if err := json.Unmarshal(input, &req); err != nil {
		return storeFetchResponse{Error: &Error{Code: CodeInvalidInput, Message: err.Error()}}
	}

	return h.fetchToStore(ctx, req)
}

// fetchToStore downloads a URL into the storage under the plugin's approved
// hosts and credentials.
func (h *hostFunctions) fetchToStore(ctx context.Context, req storeFetchRequest) storeFetchResponse {
	resp, herr := h.do(ctx, http.MethodGet, req.URL, req.Headers, req.Credential, nil)
	if herr != nil {
		return storeFetchResponse{Error: herr}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return storeFetchResponse{Error: statusError(resp.StatusCode)}
	}

	counted := &countingReader{r: resp.Body}
	ref, err := h.host.Storage.Put(ctx, counted)
	if err != nil {
		return storeFetchResponse{Error: &Error{Code: CodeUnavailable, Message: "storing the download: " + err.Error(), Retryable: true}}
	}

	return storeFetchResponse{Ref: ref, Size: counted.n, MediaType: resp.Header.Get("Content-Type")}
}

// ---- orc_store_read and orc_store_put ----

// storeRead returns a stored file's content, for a plugin that works on it
// itself instead of sending it to a service. Reading needs no permission: a
// plugin can already send any stored file to its approved hosts with
// body_ref, and a ref is the hash of content it was given.
func (h *hostFunctions) storeRead(ctx context.Context, input []byte) any {
	var req storeReadRequest
	if err := json.Unmarshal(input, &req); err != nil {
		return storeReadResponse{Error: &Error{Code: CodeInvalidInput, Message: err.Error()}}
	}

	size, err := h.host.Storage.Size(ctx, req.Ref)
	if err != nil {
		return storeReadResponse{Error: &Error{Code: CodeNotFound, Message: fmt.Sprintf("%s: %v", req.Ref, err)}}
	}
	if size > MaxStoreBytes {
		return storeReadResponse{Error: &Error{Code: CodeTooLarge, Message: fmt.Sprintf("%s is %d bytes, over the %d orc_store_read returns", req.Ref, size, MaxStoreBytes)}}
	}

	data, err := storage.ReadAll(ctx, h.host.Storage, req.Ref)
	if err != nil {
		return storeReadResponse{Error: &Error{Code: CodeUnavailable, Message: fmt.Sprintf("%s: %v", req.Ref, err), Retryable: true}}
	}

	return storeReadResponse{Data: data, Size: int64(len(data))}
}

// storePut stores content a plugin made itself and returns its ref, which
// the plugin returns as an output.
func (h *hostFunctions) storePut(ctx context.Context, input []byte) any {
	var req storePutRequest
	if err := json.Unmarshal(input, &req); err != nil {
		return storePutResponse{Error: &Error{Code: CodeInvalidInput, Message: err.Error()}}
	}
	if len(req.Data) == 0 {
		return storePutResponse{Error: &Error{Code: CodeInvalidInput, Message: "orc_store_put needs data"}}
	}
	if len(req.Data) > MaxStoreBytes {
		return storePutResponse{Error: &Error{Code: CodeTooLarge, Message: fmt.Sprintf("the content is %d bytes, over the %d orc_store_put stores", len(req.Data), MaxStoreBytes)}}
	}

	ref, err := h.host.Storage.Put(ctx, bytes.NewReader(req.Data))
	if err != nil {
		return storePutResponse{Error: &Error{Code: CodeUnavailable, Message: "storing the content: " + err.Error(), Retryable: true}}
	}

	return storePutResponse{Ref: ref, Size: int64(len(req.Data))}
}

// ---- orc_log ----

func (h *hostFunctions) log(_ context.Context, p *extism.CurrentPlugin, stack []uint64) {
	input, err := p.ReadBytes(stack[0])
	if err != nil || h.host.Log == nil {
		return
	}

	var line logRequest
	if json.Unmarshal(input, &line) != nil {
		return
	}

	level := line.Level
	if level == "" {
		level = "info"
	}

	fmt.Fprintf(h.host.Log, "[%s] %s: %s\n", h.name, level, strings.TrimRight(line.Message, "\n"))
}

// ---- Requests ----

// do makes a request after checking the URL's host against the approved
// hosts, and adds the named credential. Redirects are checked the same way.
func (h *hostFunctions) do(ctx context.Context, method, rawURL string, headers map[string]string, credential string, body io.Reader) (*http.Response, *Error) {
	target, err := url.Parse(rawURL)
	if err != nil || (target.Scheme != "https" && target.Scheme != "http") {
		return nil, &Error{Code: CodeInvalidInput, Message: fmt.Sprintf("%q is not an http(s) URL", rawURL)}
	}

	if !h.permissions.HostAllowed(target.Hostname()) {
		return nil, &Error{Code: CodeForbidden, Message: fmt.Sprintf("host %s is not among the hosts this plugin was approved for", target.Hostname())}
	}

	if method == "" {
		method = http.MethodGet
	}

	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, &Error{Code: CodeInvalidInput, Message: err.Error()}
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	// A stored body goes with its exact length: storage uploads refuse a
	// chunked body or a missing Content-Length.
	if sized, ok := body.(sizedBody); ok {
		req.ContentLength = sized.size
	}

	// A secret sent in the URL must not come back to the plugin in an
	// error, which quotes the URL.
	var inURL string
	if credential != "" {
		var herr *Error
		if inURL, herr = h.addCredential(req, credential); herr != nil {
			return nil, herr
		}
	}

	resp, err := h.client().Do(req)
	if err != nil {
		var forbidden *Error
		if errors.As(err, &forbidden) {
			return nil, forbidden
		}
		return nil, &Error{Code: CodeUnavailable, Message: redact(err.Error(), inURL), Retryable: true}
	}

	return resp, nil
}

// addCredential adds the named credential to a request, as its header or
// query parameter. It returns the secret when it went in the URL.
func (h *hostFunctions) addCredential(req *http.Request, name string) (string, *Error) {
	credential, ok := h.permissions.Credential(name)
	if !ok {
		return "", &Error{Code: CodeForbidden, Message: fmt.Sprintf("credential %q is not among the credentials this plugin was approved for", name)}
	}

	if h.host.Credentials == nil {
		return "", &Error{Code: CodeUnauthorized, Message: fmt.Sprintf("credential %q is not available", name)}
	}

	secret, found, err := h.host.Credentials.Lookup(name)
	if err != nil {
		return "", &Error{Code: CodeInternal, Message: err.Error()}
	}
	if !found {
		return "", &Error{Code: CodeUnauthorized, Message: fmt.Sprintf("credential %q is not set: %s", name, h.host.Credentials.Hint(name))}
	}

	if credential.Query != "" {
		query := req.URL.Query()
		query.Set(credential.Query, secret)
		req.URL.RawQuery = query.Encode()

		return secret, nil
	}

	header, value := credential.HeaderValue(secret)
	req.Header.Set(header, value)

	return "", nil
}

// client returns the host's HTTP client with a redirect policy that keeps
// every hop inside the approved hosts.
func (h *hostFunctions) client() *http.Client {
	base := h.host.HTTP
	if base == nil {
		base = http.DefaultClient
	}

	client := *base
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if !h.permissions.HostAllowed(req.URL.Hostname()) {
			return &Error{Code: CodeForbidden, Message: fmt.Sprintf("a redirect to %s left the hosts this plugin was approved for", req.URL.Hostname())}
		}
		return nil
	}

	return &client
}

// ---- Helpers ----

func statusError(status int) *Error {
	e := &Error{Code: CodeUnavailable, Message: fmt.Sprintf("the server returned %d", status)}

	switch {
	case status == http.StatusUnauthorized:
		e.Code = CodeUnauthorized
	case status == http.StatusForbidden:
		e.Code = CodeForbidden
	case status == http.StatusNotFound:
		e.Code = CodeNotFound
	case status == http.StatusTooManyRequests:
		e.Code, e.Retryable = CodeRateLimited, true
	case status >= 500:
		e.Retryable = true
	}

	return e
}

// redact removes a secret from a message, as it appears raw or escaped in a
// URL.
func redact(message, secret string) string {
	if secret == "" {
		return message
	}

	for _, form := range []string{url.QueryEscape(secret), url.PathEscape(secret), secret} {
		message = strings.ReplaceAll(message, form, "REDACTED")
	}

	return message
}

func flatten(header http.Header) map[string]string {
	out := make(map[string]string, len(header))
	for key, values := range header {
		out[strings.ToLower(key)] = strings.Join(values, ", ")
	}

	return out
}

// sizedBody is a request body whose length is known before it is read.
type sizedBody struct {
	io.Reader
	size int64
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)

	return n, err
}
