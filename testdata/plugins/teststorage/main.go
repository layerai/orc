// Command teststorage is the storage plugin orc's test runs use, written with
// the SDK. It keeps outputs in the test server's object store: POST /has
// lists what the store holds, and objects live at /objects/<hex>, uploaded
// with PUT and downloaded with GET. Uploads and downloads carry the store
// credential, which orc adds and the plugin never sees.
//
// A file's ID is "obj-" and the start of its hash. The plugin returns it from
// PutURL and checks the ID orc passes back, refusing a file whose ID is not
// its own, so tests see that orc records and returns it.
//
// It keeps metrics too: it posts each import to the server's
// /metrics/import and each query to /metrics/query.
package main

import (
	"strings"

	"github.com/layerai/orc/sdk"
)

func init() {
	sdk.Register(sdk.Plugin{
		Description: sdk.Description{
			Name:    "teststorage",
			Version: "0.0.1",
			Types:   []string{"storage"},
			Permissions: sdk.Permissions{
				Hosts:       []string{"127.0.0.1"},
				Credentials: []sdk.Credential{{Name: "store", Description: "The test store's token"}},
			},
		},
		Storage: store{},
	})
}

func main() {}

type store struct{}

func endpoint() string {
	value, _ := sdk.Config("endpoint")
	return value
}

func object(ref string) string {
	return endpoint() + "/objects/" + strings.TrimPrefix(ref, "sha256:")
}

func id(ref string) string {
	return "obj-" + strings.TrimPrefix(ref, "sha256:")[:12]
}

func (store) Has(files []sdk.File) ([]sdk.File, error) {
	refs := make([]string, 0, len(files))
	for _, f := range files {
		if f.ID != "" && f.ID != id(f.Ref) {
			return nil, sdk.Errorf(sdk.CodeInvalidInput, "%s is not the ID of %s", f.ID, f.Ref)
		}
		refs = append(refs, f.Ref)
	}

	var reply struct {
		Files []sdk.File `json:"files"`
	}
	if err := sdk.JSON("POST", endpoint()+"/has", "store", map[string]any{"refs": refs}, &reply); err != nil {
		return nil, err
	}
	for i := range reply.Files {
		reply.Files[i].ID = id(reply.Files[i].Ref)
	}

	return reply.Files, nil
}

func (store) PutURL(f sdk.File) (*sdk.Transfer, error) {
	return &sdk.Transfer{
		URL:        object(f.Ref),
		Method:     "PUT",
		Headers:    map[string]string{"Content-Type": f.MediaType},
		Credential: "store",
		ID:         id(f.Ref),
	}, nil
}

func (s store) GetURL(f sdk.File) (*sdk.Transfer, error) {
	if f.ID != id(f.Ref) {
		return nil, sdk.Errorf(sdk.CodeInvalidInput, "orc passed ID %q for %s, not the one the upload returned", f.ID, f.Ref)
	}

	held, err := s.Has([]sdk.File{f})
	if err != nil {
		return nil, err
	}
	if len(held) == 0 {
		return nil, sdk.Errorf(sdk.CodeNotFound, "the store does not hold %s", f.Ref)
	}

	return &sdk.Transfer{URL: object(f.Ref), Credential: "store"}, nil
}

func (store) ImportMetrics(rec sdk.MetricsRecord) (string, error) {
	var reply struct {
		ID string `json:"id"`
	}
	if err := sdk.JSON("POST", endpoint()+"/metrics/import", "store", rec, &reply); err != nil {
		return "", err
	}

	return reply.ID, nil
}

func (store) QueryMetrics(q sdk.MetricsQuery) (*sdk.MetricsResult, error) {
	var res sdk.MetricsResult
	if err := sdk.JSON("POST", endpoint()+"/metrics/query", "store", q, &res); err != nil {
		return nil, err
	}

	return &res, nil
}
