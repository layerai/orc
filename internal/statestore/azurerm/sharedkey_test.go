package azurerm

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// The signatures Azure's own Go SDK (azblob 1.8.4) made for these requests,
// with the key base64("not a real key").
func TestSharedKeyMatchesAzuresSDK(t *testing.T) {
	const (
		blobURL = "https://orcstate.blob.core.windows.net/state/orc/frost%20fall.json"
		date    = "Wed, 16 Dec 2026 08:52:09 GMT"
	)

	cases := map[string]struct {
		method, body string
		headers      map[string]string
		want         string
	}{
		"get": {
			http.MethodGet, "",
			map[string]string{"Accept": "application/octet-stream"},
			"SharedKey orcstate:h5mC8pkuj/6vlt6BCZS63VgrR+jogwZV/Fh9oLRJnBI=",
		},
		"put over a version": {
			http.MethodPut, `{"a":1}`,
			map[string]string{"Content-Type": "application/octet-stream", "If-Match": `"0x8DC"`, "x-ms-blob-content-type": "application/json", "x-ms-blob-type": "BlockBlob"},
			"SharedKey orcstate:41fAexqBVUrzMm21e80MQlRe2ypjJ/DwuSaUPptRQCI=",
		},
		"first put": {
			http.MethodPut, `{}`,
			map[string]string{"Content-Type": "application/octet-stream", "If-None-Match": "*", "x-ms-blob-type": "BlockBlob"},
			"SharedKey orcstate:2dTGVg6Ad9HiIBxHmm2XfxlEUJISKN++SBI++yMlxDs=",
		},
	}

	sign, err := sharedKey("orcstate", "bm90IGEgcmVhbCBrZXk=")
	if err != nil {
		t.Fatal(err)
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, blobURL, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if tc.body == "" {
				req.ContentLength = 0
			}
			req.Header.Set("x-ms-date", date)
			req.Header.Set("x-ms-version", "2026-12-06")
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}

			if err := sign(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			if got := req.Header.Get("Authorization"); got != tc.want {
				t.Errorf("Authorization = %s\nwant            %s\nstring to sign:\n%s", got, tc.want, stringToSign("orcstate", req))
			}
		})
	}
}
