// Command testprovider is the provider plugin orc's build tests run, written
// with the SDK. test.sync finishes on submit with an output it stored
// through orc, asking the media server for the route's model when there is
// one; test.async returns a job that finishes after the configured
// delay with an output URL orc downloads.
package main

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/layerai/orc/sdk"
)

func init() {
	sdk.Register(sdk.Plugin{
		Description: sdk.Description{
			Name:        "testprovider",
			Version:     "0.0.1",
			Types:       []string{"provider"},
			Provider:    &sdk.ProviderInfo{Recipes: []string{"test.*"}, Models: map[string][]string{"test.sync": {"sketch-v1", "sketch-v2"}}},
			Permissions: sdk.Permissions{Hosts: []string{"127.0.0.1"}},
		},
		Provider: provider{},
	})
}

func main() {}

type provider struct{}

func endpoint() string {
	value, _ := sdk.Config("endpoint")
	return value
}

func mediaURL(node, model string) string {
	query := url.Values{"node": {node}}
	if model != "" {
		query.Set("model", model)
	}

	return endpoint() + "/media?" + query.Encode()
}

func (provider) Submit(req sdk.Request) (*sdk.Submission, error) {
	switch req.Recipe {
	case "test.sync":
		stored, err := sdk.StoreFetch(mediaURL(req.Node, req.Model), "")
		if err != nil {
			return nil, err
		}
		return &sdk.Submission{Outputs: []sdk.Output{{Ref: stored.Ref, MediaType: stored.MediaType}}}, nil

	case "test.async":
		sdk.Log("info", "submitted "+req.Node)
		return &sdk.Submission{Job: fmt.Sprintf("%d|%s", time.Now().UnixMilli(), req.Node)}, nil
	}

	return nil, sdk.Errorf(sdk.CodeInvalidInput, "unknown recipe %s", req.Recipe)
}

// Poll is stateless: the job ID carries the submit time and the node.
func (provider) Poll(job string) (*sdk.Status, error) {
	submitted, node, ok := strings.Cut(job, "|")
	at, err := strconv.ParseInt(submitted, 10, 64)
	if !ok || err != nil {
		return nil, sdk.Errorf(sdk.CodeNotFound, "unknown job %s", job)
	}

	delay, _ := strconv.Atoi(configOr("delay_ms", "0"))
	if time.Now().UnixMilli()-at < int64(delay) {
		return sdk.Running(0.5, 20), nil
	}

	return sdk.Done(sdk.Output{URL: mediaURL(node, ""), MediaType: "image/png"}), nil
}

func (provider) Cancel(job string) error {
	sdk.Log("info", "canceled "+job)
	return nil
}

func configOr(key, fallback string) string {
	if value, ok := sdk.Config(key); ok {
		return value
	}
	return fallback
}
