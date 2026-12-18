// Command testmetrics is the metrics plugin orc's test runs use, written with
// the SDK. It posts each request to the test server's /metrics and returns
// the rows the server answers with, so a test decides what the source
// reports. Its numbers settle over 2 days, and it declares
// sessions_per_user, a metric of its own that is not additive.
package main

import "github.com/layerai/orc/sdk"

func init() {
	sdk.Register(sdk.Plugin{
		Description: sdk.Description{
			Name:    "testmetrics",
			Version: "0.0.1",
			Types:   []string{"metrics"},
			Metrics: &sdk.MetricsInfo{
				SettleDays: 2,
				Custom:     map[string]sdk.MetricInfo{"sessions_per_user": {Additive: false}},
			},
			Permissions: sdk.Permissions{Hosts: []string{"127.0.0.1"}},
		},
		Metrics: source{},
	})
}

func main() {}

type source struct{}

func (source) Fetch(req sdk.MetricsRequest) ([]sdk.MetricsRow, error) {
	endpoint, _ := sdk.Config("endpoint")

	var reply struct {
		Rows []sdk.MetricsRow `json:"rows"`
	}
	if err := sdk.JSON("POST", endpoint+"/metrics", "", req, &reply); err != nil {
		return nil, err
	}

	return reply.Rows, nil
}
