// Command testgenerator is the generator plugin orc's build tests run, written
// with the SDK. test.sync finishes on submit with an output it stored
// through orc, asking the media server for the route's model when there is
// one, or for the model a test.example/model annotation names; test.local
// reads its inputs' files from the store and stores their contents joined,
// working on them itself as a local tool would; test.async returns a job
// that finishes after the configured delay with an output URL orc downloads.
//
// It treats its inputs as a service would: it "uploads" each input file
// and "makes" a resource for each input node, reporting their IDs, and logs
// when orc passes an ID back instead, so tests see the IDs round-trip.
//
// It imports any ID but "missing" at once, with an output the media server
// makes for the ID, and reports the ID as the asset's resource.
//
// It runs reviews: a test.async job for a request that asks for one waits at
// the media server's /session link until the server's /review answers that
// the node is approved, then reports it done with the files generated, or
// the files it was asked to review.
package main

import (
	"encoding/json"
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
			Name:        "testgenerator",
			Version:     "0.0.1",
			Types:       []string{"generator"},
			Generator:   &sdk.GeneratorInfo{Recipes: []string{"test.*"}, Models: map[string][]string{"test.sync": {"sketch-v1", "sketch-v2"}}, Annotations: []string{"test.example"}, Review: true},
			Permissions: sdk.Permissions{Hosts: []string{"127.0.0.1"}},
		},
		Generator: generator{},
		Describe: func(d *sdk.Description) error {
			// A server the project configures is a host to approve.
			if host, ok := sdk.Config("server_host"); ok && host != "" {
				d.Permissions.Hosts = append(d.Permissions.Hosts, host)
			}
			return nil
		},
	})
}

func main() {}

type generator struct{}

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

func (generator) Submit(req sdk.Request) (*sdk.Submission, error) {
	made := resources(req)

	// A prompt can ask for a refusal, after the resources are made.
	if req.Prompt == "refuse" {
		return nil, &sdk.Error{Code: sdk.CodeInvalidInput, Message: "refused " + req.Node, Resources: made}
	}

	switch req.Recipe {
	case "test.sync":
		// An asset's annotation picks the model over the route's.
		model := req.Model
		if annotated, ok := req.Annotations["test.example/model"]; ok {
			model = annotated
		}

		stored, err := sdk.StoreFetch(mediaURL(req.Node, model), "")
		if err != nil {
			return nil, err
		}
		return &sdk.Submission{Outputs: []sdk.Output{{Ref: stored.Ref, MediaType: stored.MediaType}}, Resources: made}, nil

	case "test.local":
		var joined []byte
		for _, in := range req.Inputs {
			for _, ref := range in.Refs {
				data, err := sdk.StoreRead(ref)
				if err != nil {
					return nil, err
				}
				joined = append(joined, data...)
			}
		}

		stored, err := sdk.StorePut(append([]byte("local: "), joined...))
		if err != nil {
			return nil, err
		}
		return &sdk.Submission{Outputs: []sdk.Output{{Ref: stored.Ref, MediaType: "image/png"}}}, nil

	case "test.async":
		sdk.Log("info", "submitted "+req.Node)
		job := fmt.Sprintf("%d|%s", time.Now().UnixMilli(), req.Node)
		if req.Review != nil {
			// The job carries what it reviews: the files it was given, or
			// none for the files it generates.
			reviewed, err := json.Marshal(req.Review.Outputs)
			if err != nil {
				return nil, err
			}
			job += "|" + string(reviewed)
		}
		return &sdk.Submission{Job: job, Resources: made}, nil
	}

	return nil, sdk.Errorf(sdk.CodeInvalidInput, "unknown recipe %s", req.Recipe)
}

func (generator) Import(req sdk.ImportRequest) (*sdk.Submission, error) {
	if req.ID == "missing" {
		return nil, sdk.Errorf(sdk.CodeNotFound, "no such thing as %s", req.ID)
	}

	stored, err := sdk.StoreFetch(endpoint()+"/media?"+url.Values{"node": {"import " + req.ID}}.Encode(), "")
	if err != nil {
		return nil, err
	}
	sdk.Log("info", fmt.Sprintf("imported %s as %s", req.ID, req.Node))

	return &sdk.Submission{
		Outputs:   []sdk.Output{{Ref: stored.Ref, MediaType: stored.MediaType}},
		Resources: []sdk.Resource{{Of: req.Node, ID: req.ID, URL: "https://service.example/imports/" + req.ID}},
	}, nil
}

// resources reuses the IDs orc passes for the inputs and their files, and
// makes the ones it lacks. An input's resource is keyed by its files, so new
// files make a new one.
func resources(req sdk.Request) []sdk.Resource {
	var made []sdk.Resource

	for _, in := range req.Inputs {
		var key strings.Builder
		for _, f := range in.Files {
			key.WriteString(f.Ref)
			if f.ID != "" {
				sdk.Log("info", fmt.Sprintf("reused file %s for %s", f.ID, f.Ref))
				continue
			}
			id := "file-" + strings.TrimPrefix(f.Ref, "sha256:")[:12]
			sdk.Log("info", fmt.Sprintf("uploaded %s as %s", f.Ref, id))
			made = append(made, sdk.Resource{Of: f.Ref, ID: id})
		}

		if in.Resource != nil && in.Resource.Key == key.String() {
			sdk.Log("info", fmt.Sprintf("reused resource %s for %s", in.Resource.ID, in.Node))
			continue
		}
		id := fmt.Sprintf("res-%s-%d", in.Node, time.Now().UnixNano())
		sdk.Log("info", fmt.Sprintf("made resource %s for %s", id, in.Node))
		made = append(made, sdk.Resource{Of: in.Node, Key: key.String(), ID: id, URL: "https://service.example/resources/" + id})
	}

	return made
}

// Poll is stateless: the job ID carries the submit time, the node, and for
// a review the files under review.
func (generator) Poll(job string) (*sdk.Status, error) {
	parts := strings.SplitN(job, "|", 3)
	at, err := strconv.ParseInt(parts[0], 10, 64)
	if len(parts) < 2 || err != nil {
		return nil, sdk.Errorf(sdk.CodeNotFound, "unknown job %s", job)
	}
	node := parts[1]

	delay, _ := strconv.Atoi(configOr("delay_ms", "0"))
	if time.Now().UnixMilli()-at < int64(delay) {
		return sdk.Running(0.5, 20), nil
	}

	outputs := []sdk.Output{{URL: mediaURL(node, ""), MediaType: "image/png"}}
	if len(parts) < 3 {
		return sdk.Done(outputs...), nil
	}

	var reviewed []sdk.File
	if err := json.Unmarshal([]byte(parts[2]), &reviewed); err != nil {
		return nil, sdk.Errorf(sdk.CodeNotFound, "unknown job %s", job)
	}
	if len(reviewed) > 0 {
		outputs = nil
		for _, f := range reviewed {
			outputs = append(outputs, sdk.Output{Ref: f.Ref, MediaType: f.MediaType})
		}
	}

	var answer struct {
		Approved bool   `json:"approved"`
		By       string `json:"by"`
	}
	if err := sdk.JSON("GET", endpoint()+"/review?"+url.Values{"node": {node}}.Encode(), "", nil, &answer); err != nil {
		return nil, err
	}
	if !answer.Approved {
		return sdk.Waiting(endpoint()+"/session?"+url.Values{"node": {node}}.Encode(), "Approve "+node, 20), nil
	}

	return sdk.Approved(answer.By, outputs...), nil
}

func (generator) Cancel(job string) error {
	sdk.Log("info", "canceled "+job)
	return nil
}

func configOr(key, fallback string) string {
	if value, ok := sdk.Config(key); ok {
		return value
	}
	return fallback
}
