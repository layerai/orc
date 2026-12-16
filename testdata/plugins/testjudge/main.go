// Command testjudge is the judge plugin orc's test runs use, written with the
// SDK. It reports every submission to the test server's /judgments endpoint,
// so a test can count them and see what the judge received. A case fails when
// its assertion mentions "fail". With delay_ms set it judges through a job
// that finishes after that delay; otherwise it answers at once.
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
			Name:        "testjudge",
			Version:     "0.0.1",
			Types:       []string{"judge"},
			Judge:       &sdk.JudgeInfo{Models: []string{"checker-v1", "checker-v2"}},
			Permissions: sdk.Permissions{Hosts: []string{"127.0.0.1"}},
		},
		Judge: judge{},
	})
}

func main() {}

type judge struct{}

func configOr(key, fallback string) string {
	if value, ok := sdk.Config(key); ok {
		return value
	}
	return fallback
}

func (judge) Submit(req sdk.JudgeRequest) (*sdk.JudgeSubmission, error) {
	if err := sdk.JSON("POST", configOr("endpoint", "")+"/judgments", "", req, nil); err != nil {
		return nil, err
	}

	pass := !strings.Contains(req.Test.Assert, "fail")
	reason := describe(req)

	delay, _ := strconv.Atoi(configOr("delay_ms", "0"))
	if delay == 0 {
		return &sdk.JudgeSubmission{Verdict: verdict(pass, reason)}, nil
	}

	// The job carries everything Poll needs: when it was submitted, and the
	// verdict it will give.
	return &sdk.JudgeSubmission{Job: fmt.Sprintf("%d|%t|%s", time.Now().UnixMilli(), pass, reason)}, nil
}

func (judge) Poll(job string) (*sdk.JudgeStatus, error) {
	parts := strings.SplitN(job, "|", 3)
	if len(parts) != 3 {
		return nil, sdk.Errorf(sdk.CodeNotFound, "unknown job %s", job)
	}
	at, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return nil, sdk.Errorf(sdk.CodeNotFound, "unknown job %s", job)
	}

	delay, _ := strconv.Atoi(configOr("delay_ms", "0"))
	if time.Now().UnixMilli()-at < int64(delay) {
		return sdk.Judging(20), nil
	}

	return sdk.Judged(*verdict(parts[1] == "true", parts[2])), nil
}

func (judge) Cancel(job string) error {
	sdk.Log("info", "canceled "+job)
	return nil
}

func verdict(pass bool, reason string) *sdk.Verdict {
	score := 0.0
	if pass {
		score = 1
	}
	return &sdk.Verdict{Pass: pass, Score: &score, Reasons: []string{reason}}
}

// describe says what the judge was given, so a test can check it.
func describe(req sdk.JudgeRequest) string {
	var media []string
	for _, f := range req.Output.Files {
		media = append(media, f.MediaType)
	}

	parts := []string{fmt.Sprintf("files=%s", strings.Join(media, ","))}
	if req.Target != nil {
		parts = append(parts, "target="+req.Target.ID)
		if req.Target.SafeZone != nil {
			parts = append(parts, "safe_zone")
		}
	}
	if req.Entity != nil {
		parts = append(parts, fmt.Sprintf("entity=%s:%d", req.Entity.Node, len(req.Entity.Files)))
	}

	return strings.Join(parts, " ")
}
