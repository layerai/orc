package sdk

import (
	"encoding/json"

	"github.com/extism/go-pdk"
)

// ---- Host functions ----

//go:wasmimport extism:host/user orc_http
func orcHTTP(ptr uint64) uint64

//go:wasmimport extism:host/user orc_store_fetch
func orcStoreFetch(ptr uint64) uint64

//go:wasmimport extism:host/user orc_store_read
func orcStoreRead(ptr uint64) uint64

//go:wasmimport extism:host/user orc_store_put
func orcStorePut(ptr uint64) uint64

//go:wasmimport extism:host/user orc_log
func orcLog(ptr uint64)

// call sends v as JSON to a host function and decodes the reply into out.
func call(fn func(uint64) uint64, v, out any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}

	in := pdk.AllocateBytes(data)
	reply := pdk.FindMemory(fn(in.Offset()))

	return json.Unmarshal(reply.ReadBytes(), out)
}

// ---- HTTP ----

// HTTPRequest is a request orc makes for the plugin. The URL's host must be
// among the plugin's approved hosts.
type HTTPRequest struct {
	Method  string            `json:"method,omitempty"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`

	// Body is sent as is. BodyRef sends a stored file instead, which the
	// plugin never has to read.
	Body    []byte `json:"body,omitempty"`
	BodyRef string `json:"body_ref,omitempty"`

	// Multipart sends a multipart/form-data body instead, with its files
	// streamed from the store, for upload APIs that take forms. orc sets
	// the Content-Type header. Send one of Body, BodyRef and Multipart.
	Multipart *Multipart `json:"multipart,omitempty"`

	// Credential names an approved credential orc adds to the request.
	Credential string `json:"credential,omitempty"`
}

// Multipart is a multipart/form-data body: text fields, then stored files.
type Multipart struct {
	Fields map[string]string `json:"fields,omitempty"`
	Files  []MultipartFile   `json:"files,omitempty"`
}

// MultipartFile is one stored file in a form, sent under Field with the
// given file name and media type (application/octet-stream when empty).
type MultipartFile struct {
	Field     string `json:"field"`
	Filename  string `json:"filename"`
	Ref       string `json:"ref"`
	MediaType string `json:"media_type,omitempty"`
}

// HTTPResponse is the reply, capped at 8 MB. Use StoreFetch for larger
// content.
type HTTPResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"`
}

type httpReply struct {
	HTTPResponse
	Error *Error `json:"error,omitempty"`
}

// HTTP makes a request through orc. A refused request (a host or credential
// that was not approved) returns an *Error; a non-2xx status does not.
func HTTP(req HTTPRequest) (*HTTPResponse, error) {
	var reply httpReply
	if err := call(orcHTTP, req, &reply); err != nil {
		return nil, Errorf(CodeInternal, "orc_http: %v", err)
	}
	if reply.Error != nil {
		return nil, reply.Error
	}

	return &reply.HTTPResponse, nil
}

// JSON makes a request with a JSON body and decodes a 2xx JSON reply into
// out. Other statuses become errors with a matching code.
func JSON(method, url, credential string, body, out any) error {
	req := HTTPRequest{Method: method, URL: url, Credential: credential, Headers: map[string]string{"Accept": "application/json"}}

	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		req.Body = data
		req.Headers["Content-Type"] = "application/json"
	}

	resp, err := HTTP(req)
	if err != nil {
		return err
	}
	if resp.Status < 200 || resp.Status > 299 {
		return statusError(method, url, resp.Status)
	}
	if out == nil {
		return nil
	}

	return json.Unmarshal(resp.Body, out)
}

func statusError(method, url string, status int) *Error {
	e := Errorf(CodeUnavailable, "%s %s returned %d", method, url, status)

	switch {
	case status == 401:
		e.Code = CodeUnauthorized
	case status == 403:
		e.Code = CodeForbidden
	case status == 404:
		e.Code = CodeNotFound
	case status == 400 || status == 422:
		e.Code = CodeRejected
	case status == 429:
		e.Code, e.Retryable = CodeRateLimited, true
	case status >= 500:
		e.Retryable = true
	}

	return e
}

// ---- Store ----

// Stored is a file in orc's store: one orc downloaded, or one the plugin put.
type Stored struct {
	Ref       string `json:"ref"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type,omitempty"`
}

type storeReply struct {
	Stored
	Error *Error `json:"error,omitempty"`
}

// StoreFetch has orc download a URL straight into its store, so the content
// never passes through the plugin. Return Output{Ref: stored.Ref} for it.
func StoreFetch(url, credential string) (*Stored, error) {
	req := map[string]string{"url": url, "credential": credential}

	var reply storeReply
	if err := call(orcStoreFetch, req, &reply); err != nil {
		return nil, Errorf(CodeInternal, "orc_store_fetch: %v", err)
	}
	if reply.Error != nil {
		return nil, reply.Error
	}

	return &reply.Stored, nil
}

// StoreRead returns a stored file's content, such as an input's file, for a
// plugin that works on it itself. Files over 64 MB fail with CodeTooLarge;
// send those to a service with HTTPRequest.BodyRef instead.
func StoreRead(ref string) ([]byte, error) {
	var reply struct {
		Data  []byte `json:"data"`
		Error *Error `json:"error,omitempty"`
	}
	if err := call(orcStoreRead, map[string]string{"ref": ref}, &reply); err != nil {
		return nil, Errorf(CodeInternal, "orc_store_read: %v", err)
	}
	if reply.Error != nil {
		return nil, reply.Error
	}

	return reply.Data, nil
}

// StorePut stores content the plugin made, up to 64 MB, and returns its ref.
// Return Output{Ref: stored.Ref, MediaType: ...} for it.
func StorePut(data []byte) (*Stored, error) {
	var reply storeReply
	if err := call(orcStorePut, map[string][]byte{"data": data}, &reply); err != nil {
		return nil, Errorf(CodeInternal, "orc_store_put: %v", err)
	}
	if reply.Error != nil {
		return nil, reply.Error
	}

	return &reply.Stored, nil
}

// ---- Log and config ----

// Log writes a line to orc's output, prefixed with the plugin's name.
func Log(level, message string) {
	data, _ := json.Marshal(map[string]string{"level": level, "message": message})
	mem := pdk.AllocateBytes(data)
	orcLog(mem.Offset())
}

// Config returns a value from the plugin's config block in project.yaml.
// Values that are not strings arrive as JSON.
func Config(key string) (string, bool) {
	return pdk.GetConfig(key)
}
