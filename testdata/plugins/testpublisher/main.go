// Command testpublisher is the publisher plugin orc's publish tests run,
// written with the SDK. It ships to gplay.* targets, reports every
// publication and retirement to the test server, and, with delay_ms set,
// publishes through a job that finishes after that delay. With rename set,
// it reports that the destination shows the creative name with a code
// appended, as some destinations do.
package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/layerai/orc/sdk"
)

func init() {
	sdk.Register(sdk.Plugin{
		Description: sdk.Description{
			Name:        "testpublisher",
			Version:     "0.0.1",
			Types:       []string{"publisher"},
			Publisher:   &sdk.PublisherInfo{Targets: []string{"gplay.*"}},
			Permissions: sdk.Permissions{Hosts: []string{"127.0.0.1"}},
		},
		Publisher: publisher{},
	})
}

func main() {}

type publisher struct{}

func configOr(key, fallback string) string {
	if value, ok := sdk.Config(key); ok {
		return value
	}
	return fallback
}

func (publisher) Publish(req sdk.PublishRequest) (*sdk.PublishSubmission, error) {
	if err := sdk.JSON("POST", configOr("endpoint", "")+"/publications", "", req, nil); err != nil {
		return nil, err
	}

	// The external ID stamps the join key, as a real destination's ad name
	// would.
	id := "listing-" + req.Deliverable + "@" + req.Hash[len(req.Hash)-8:]

	delay, _ := strconv.Atoi(configOr("delay_ms", "0"))
	if delay == 0 {
		published := &sdk.Published{ExternalID: id}
		if configOr("rename", "") != "" {
			published.Name = req.Creative + " [E-" + req.Hash[len(req.Hash)-8:] + "]"
		}
		return &sdk.PublishSubmission{Published: published}, nil
	}

	return &sdk.PublishSubmission{Job: fmt.Sprintf("%d|%s", time.Now().UnixMilli(), id)}, nil
}

func (publisher) Poll(job string) (*sdk.PublishStatus, error) {
	submitted, id, ok := strings.Cut(job, "|")
	at, err := strconv.ParseInt(submitted, 10, 64)
	if !ok || err != nil {
		return nil, sdk.Errorf(sdk.CodeNotFound, "unknown job %s", job)
	}

	delay, _ := strconv.Atoi(configOr("delay_ms", "0"))
	if time.Now().UnixMilli()-at < int64(delay) {
		return sdk.Publishing(20), nil
	}

	return sdk.PublishedAs(sdk.Published{ExternalID: id, URL: "https://store.example/" + id}), nil
}

func (publisher) Retire(req sdk.RetireRequest) error {
	return sdk.JSON("POST", configOr("endpoint", "")+"/retirements", "", req, nil)
}
