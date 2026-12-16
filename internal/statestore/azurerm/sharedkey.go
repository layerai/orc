package azurerm

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// sharedKey returns an authorizer that signs requests with a storage
// account key, the Shared Key scheme the Blob service documents at
// https://learn.microsoft.com/rest/api/storageservices/authorize-with-shared-key.
func sharedKey(account, key string) (authorizer, error) {
	secret, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return nil, fmt.Errorf("the storage account key is not base64: %w", err)
	}

	return func(_ context.Context, req *http.Request) error {
		mac := hmac.New(sha256.New, secret)
		mac.Write([]byte(stringToSign(account, req)))
		req.Header.Set("Authorization", "SharedKey "+account+":"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
		return nil
	}, nil
}

func stringToSign(account string, req *http.Request) string {
	length := ""
	if req.ContentLength > 0 {
		length = fmt.Sprint(req.ContentLength)
	}

	h := req.Header
	lines := []string{
		req.Method,
		h.Get("Content-Encoding"),
		h.Get("Content-Language"),
		length,
		h.Get("Content-MD5"),
		h.Get("Content-Type"),
		"", // Date: x-ms-date is signed instead.
		h.Get("If-Modified-Since"),
		h.Get("If-Match"),
		h.Get("If-None-Match"),
		h.Get("If-Unmodified-Since"),
		h.Get("Range"),
	}

	// Canonicalized headers: every x-ms- header, lowercased and sorted.
	var names []string
	for name := range h {
		if lower := strings.ToLower(name); strings.HasPrefix(lower, "x-ms-") {
			names = append(names, lower)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		lines = append(lines, name+":"+strings.TrimSpace(strings.Join(h.Values(name), ",")))
	}

	// Canonicalized resource: the account, the escaped path, then each
	// query parameter, lowercased and sorted, with its sorted values.
	resource := "/" + account + req.URL.EscapedPath()
	query := req.URL.Query()
	params := make([]string, 0, len(query))
	for name := range query {
		params = append(params, name)
	}
	slices.Sort(params)
	for _, name := range params {
		values := slices.Clone(query[name])
		slices.Sort(values)
		resource += "\n" + strings.ToLower(name) + ":" + strings.Join(values, ",")
	}

	return strings.Join(lines, "\n") + "\n" + resource
}
