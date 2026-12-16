// Command testbackend is the backend plugin orc's test runs use, written with
// the SDK. It keeps outputs in the test server's object store: POST /has
// lists what the store holds, and objects live at /objects/<hex>, uploaded
// with PUT and downloaded with GET. Uploads and downloads carry the store
// credential, which orc adds and the plugin never sees.
package main

import (
	"strings"

	"github.com/layerai/orc/sdk"
)

func init() {
	sdk.Register(sdk.Plugin{
		Description: sdk.Description{
			Name:    "testbackend",
			Version: "0.0.1",
			Types:   []string{"backend"},
			Permissions: sdk.Permissions{
				Hosts:       []string{"127.0.0.1"},
				Credentials: []sdk.Credential{{Name: "store", Description: "The test store's token"}},
			},
		},
		Backend: store{},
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

func (store) Has(refs []string) ([]sdk.File, error) {
	var reply struct {
		Files []sdk.File `json:"files"`
	}
	if err := sdk.JSON("POST", endpoint()+"/has", "store", map[string]any{"refs": refs}, &reply); err != nil {
		return nil, err
	}

	return reply.Files, nil
}

func (store) PutURL(f sdk.File) (*sdk.Transfer, error) {
	return &sdk.Transfer{
		URL:        object(f.Ref),
		Method:     "PUT",
		Headers:    map[string]string{"Content-Type": f.MediaType},
		Credential: "store",
	}, nil
}

func (s store) GetURL(ref string) (*sdk.Transfer, error) {
	files, err := s.Has([]string{ref})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, sdk.Errorf(sdk.CodeNotFound, "the store does not hold %s", ref)
	}

	return &sdk.Transfer{URL: object(ref), Credential: "store"}, nil
}
