// Command testfeed is the feed plugin orc's test runs use, written with the
// SDK. It resolves test://<path> by fetching <endpoint>/<path> from the test
// server, so a test can change what the source holds or make it fail.
package main

import (
	"strings"

	"github.com/layerai/orc/sdk"
)

func init() {
	sdk.Register(sdk.Plugin{
		Description: sdk.Description{
			Name:        "testfeed",
			Version:     "0.0.1",
			Types:       []string{"feed"},
			Feed:        &sdk.FeedInfo{Schemes: []string{"test://"}},
			Permissions: sdk.Permissions{Hosts: []string{"127.0.0.1"}},
		},
		Feed: feed{},
	})
}

func main() {}

type feed struct{}

func (feed) Resolve(req sdk.FeedRequest) (any, error) {
	endpoint, _ := sdk.Config("endpoint")
	path, ok := strings.CutPrefix(req.Source, "test://")
	if !ok {
		return nil, sdk.Errorf(sdk.CodeInvalidInput, "%s is not a test:// source", req.Source)
	}

	var snapshot any
	if err := sdk.JSON("GET", endpoint+"/"+path, "", nil, &snapshot); err != nil {
		return nil, err
	}

	return snapshot, nil
}
