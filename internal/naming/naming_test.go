package naming

import (
	"strings"
	"testing"

	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/targets"
)

func TestName(t *testing.T) {
	set := &targets.Set{Specs: map[string]*targets.Spec{
		"meta.reels":     {ID: "meta.reels", Network: "meta", Placement: "reels"},
		"applovin.video": {ID: "applovin.video", Name: &targets.NameLimit{MaxLength: 30}},
	}}
	in := Instance{
		Deliverable: "ua_video",
		Target:      "meta.reels",
		AxisNames:   []string{"target", "locale", "opening"},
		Axes:        map[string]string{"target": "meta.reels", "locale": "pt-BR", "opening": "Reward!"},
		Labels:      map[string]string{"channel": "paid"},
	}
	conv := Convention{Project: "frostfall", ProjectLabels: map[string]string{"code": "FF"}, Targets: set}

	for _, tc := range []struct {
		naming spec.Naming
		target string
		want   string
	}{
		// Without a convention: the deliverable and its axis values.
		{want: "ua_video_meta_reels_pt_br_reward_v3"},
		{
			naming: spec.Naming{Fields: []string{"project.labels.code", "deliverable", "target.network", "locale", "axes.opening"}},
			want:   "ff_ua_video_meta_pt_br_reward_v3",
		},
		// The convention places the version, and a missing value is left out.
		{
			naming: spec.Naming{Separator: "-", Fields: []string{"version", "project", "labels.channel", "labels.missing", "target.placement"}},
			want:   "v3-frostfall-paid-reels",
		},
		// A network's override; a target with no spec splits at its dot.
		{
			naming: spec.Naming{Fields: []string{"project", "target"}, Networks: map[string]spec.NamingOverride{"tiktok": {Separator: "."}}},
			target: "tiktok.in_feed",
			want:   "frostfall.tiktok.in.feed.v3",
		},
	} {
		c := conv
		c.Spec = tc.naming
		i := in
		if tc.target != "" {
			i.Target = tc.target
		}
		if got := c.Name(i, 3); got != tc.want {
			t.Errorf("Name(%+v) = %s, want %s", tc.naming, got, tc.want)
		}
	}

	if got := conv.MaxLength(Instance{Target: "applovin.video"}); got != 30 {
		t.Errorf("MaxLength = %d", got)
	}
	if got := conv.MaxLength(in); got != 0 {
		t.Errorf("MaxLength without a limit = %d", got)
	}
}

func TestCheckField(t *testing.T) {
	for _, field := range []string{"project", "deliverable", "target", "target.network", "target.placement", "locale", "version", "project.labels.code", "axes.opening", "labels.channel"} {
		if err := CheckField(field); err != nil {
			t.Errorf("CheckField(%s) = %v", field, err)
		}
	}

	for field, want := range map[string]string{
		"campaign":        "unknown field",
		"axes.":           "names no axis",
		"labels.a.b":      "names no label",
		"project.labels.": "names no label",
	} {
		if err := CheckField(field); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("CheckField(%s) = %v, want %q", field, err, want)
		}
	}
}

func TestKey(t *testing.T) {
	if got := Key("  FF_UA_Video_V2 \t"); got != "ff_ua_video_v2" {
		t.Errorf("Key = %q", got)
	}
}
