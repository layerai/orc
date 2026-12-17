// Package targets reads destination specs in the orc-targets/v1 format: what
// each placement on each network, store or channel accepts.
//
// A project pins a release of a targets repository (layerai/orc-targets by
// default) and may add or override specs with orc-targets/v1 files of its own.
// Deliverables are conformed to their target's spec when they are built, and
// lint checks them against it.
package targets

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	"golang.org/x/text/width"

	"github.com/layerai/orc/internal/diag"
)

// APIVersion is the spec format this engine reads.
const APIVersion = "orc-targets/v1"

// Media kinds a target accepts.
const (
	MediaImage    = "image"
	MediaVideo    = "video"
	MediaAudio    = "audio"
	MediaPlayable = "playable"
	MediaModel    = "model"
)

var mediaKinds = []string{MediaImage, MediaVideo, MediaAudio, MediaPlayable, MediaModel}

var (
	idPattern    = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	ratioPattern = regexp.MustCompile(`^[0-9]+:[0-9]+$`)
)

// Spec is what one placement accepts.
type Spec struct {
	ID           string               `yaml:"id" json:"id"`
	Network      string               `yaml:"network" json:"network,omitempty"`
	Placement    string               `yaml:"placement" json:"placement,omitempty"`
	Media        []string             `yaml:"media" json:"media"`
	AspectRatios []string             `yaml:"aspect_ratios" json:"aspect_ratios,omitempty"`
	Size         []int                `yaml:"size" json:"size,omitempty"`
	Duration     *Range               `yaml:"duration" json:"duration,omitempty"`
	MaxBytes     int64                `yaml:"max_bytes" json:"max_bytes,omitempty"`
	SafeZone     *SafeZone            `yaml:"safe_zone" json:"safe_zone,omitempty"`
	Text         map[string]TextLimit `yaml:"text" json:"text,omitempty"`
	Name         *NameLimit           `yaml:"name" json:"name,omitempty"`
	Verified     bool                 `yaml:"verified" json:"verified,omitempty"`
	Sources      []Source             `yaml:"sources" json:"sources,omitempty"`

	// Origin says where the spec came from: a pinned release or a project file.
	Origin string `yaml:"-" json:"-"`

	// File and Line locate a spec a project file holds; both are empty for a
	// spec from a release.
	File string `yaml:"-" json:"-"`
	Line int    `yaml:"-" json:"-"`
}

// Range is an accepted length in seconds.
type Range struct {
	Min float64 `yaml:"min" json:"min,omitempty"`
	Max float64 `yaml:"max" json:"max,omitempty"`
}

// SafeZone is the insets UI overlays cover, as fractions of the frame.
type SafeZone struct {
	Top    float64 `yaml:"top" json:"top,omitempty"`
	Bottom float64 `yaml:"bottom" json:"bottom,omitempty"`
	Left   float64 `yaml:"left" json:"left,omitempty"`
	Right  float64 `yaml:"right" json:"right,omitempty"`
}

// TextLimit is a text field's limits in characters. Hard is where the
// destination rejects the text; Truncates is where it is cut behind "See more".
// FullWidth is what a full-width character (Chinese, Japanese, Korean) counts
// as; 0 and 1 both count it as one.
type TextLimit struct {
	Hard      int `yaml:"hard" json:"hard,omitempty"`
	Truncates int `yaml:"truncates" json:"truncates,omitempty"`
	FullWidth int `yaml:"full_width" json:"full_width,omitempty"`
}

// Length is how long text is by the limit's count.
func (l TextLimit) Length(text string) int {
	n := 0
	for _, r := range text {
		n += l.weight(r)
	}

	return n
}

// Cut returns the longest start of text that fits within n.
func (l TextLimit) Cut(text string, n int) string {
	used := 0
	for i, r := range text {
		used += l.weight(r)
		if used > n {
			return text[:i]
		}
	}

	return text
}

func (l TextLimit) weight(r rune) int {
	if l.FullWidth <= 1 {
		return 1
	}

	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return l.FullWidth
	}

	return 1
}

// NameLimit is what the destination accepts as a creative's name.
type NameLimit struct {
	MaxLength int `yaml:"max_length" json:"max_length,omitempty"`
}

// Source is a documentation page a verified spec was checked against.
type Source struct {
	URL     string `yaml:"url" json:"url,omitempty"`
	Checked string `yaml:"checked" json:"checked,omitempty"`
}

// Accepts reports whether the target takes a media kind.
func (s *Spec) Accepts(media string) bool {
	return slices.Contains(s.Media, media)
}

// Ratios returns the accepted aspect ratios as width / height.
func (s *Spec) Ratios() []float64 {
	out := make([]float64, 0, len(s.AspectRatios))
	for _, raw := range s.AspectRatios {
		if r, ok := parseRatio(raw); ok {
			out = append(out, r)
		}
	}

	return out
}

// RatioTolerance is how far a file's aspect ratio may be from an accepted one,
// relative to it, and still match. It absorbs rounding to whole pixels.
const RatioTolerance = 0.01

// MatchesRatio reports whether width x height is one of the accepted ratios.
// A spec with no ratios accepts any.
func (s *Spec) MatchesRatio(width, height int) bool {
	ratios := s.Ratios()
	if len(ratios) == 0 {
		return true
	}

	got := float64(width) / float64(height)
	for _, r := range ratios {
		if math.Abs(got-r)/r <= RatioTolerance {
			return true
		}
	}

	return false
}

// ConformFields are the fields that change a conformed file. A deliverable's
// hash covers these and nothing else of its target, so a change to a text
// limit or a safe zone reruns lint without rebuilding anything.
type ConformFields struct {
	ID           string   `json:"id"`
	Media        []string `json:"media"`
	AspectRatios []string `json:"aspect_ratios,omitempty"`
	Size         []int    `json:"size,omitempty"`
}

// Conform returns the fields of the spec that conforming reads.
func (s *Spec) Conform() ConformFields {
	return ConformFields{ID: s.ID, Media: s.Media, AspectRatios: s.AspectRatios, Size: s.Size}
}

func parseRatio(raw string) (float64, bool) {
	w, h, ok := strings.Cut(raw, ":")
	if !ok {
		return 0, false
	}

	width, err1 := strconv.Atoi(w)
	height, err2 := strconv.Atoi(h)
	if err1 != nil || err2 != nil || width <= 0 || height <= 0 {
		return 0, false
	}

	return float64(width) / float64(height), true
}

// ---- Decoding ----

var knownKeys = map[string]bool{
	"version": true, "id": true, "network": true, "placement": true, "media": true,
	"aspect_ratios": true, "size": true, "duration": true, "max_bytes": true,
	"safe_zone": true, "text": true, "name": true, "verified": true, "sources": true,
}

// IsSpec reports whether a YAML document declares the orc-targets/v1 format.
func IsSpec(node *yaml.Node) bool {
	if node.Kind != yaml.MappingNode {
		return false
	}

	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == "version" {
			return node.Content[i+1].Value == APIVersion
		}
	}

	return false
}

// Decode reads one spec document. file is used in diagnostics.
func Decode(file string, node *yaml.Node) (*Spec, diag.Diags) {
	var diags diag.Diags

	if node.Kind != yaml.MappingNode {
		diags.Errorf(file, node.Line, "a target spec must be a mapping")
		return nil, diags
	}

	if !IsSpec(node) {
		diags.Errorf(file, node.Line, "a target spec starts with version: %s", APIVersion)
	}

	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i]
		if !knownKeys[key.Value] {
			diags.Errorf(file, key.Line, "unknown target spec field %q", key.Value)
		}
	}

	s := &Spec{}
	if err := node.Decode(s); err != nil {
		diags.Errorf(file, node.Line, "%s", strings.TrimPrefix(err.Error(), "yaml: unmarshal errors:\n  "))
		return nil, diags
	}

	errorf := func(format string, args ...any) {
		diags.Errorf(file, node.Line, "target %s: %s", s.ID, fmt.Sprintf(format, args...))
	}

	if !idPattern.MatchString(s.ID) {
		diags.Errorf(file, node.Line, "target spec id %q must look like network.placement", s.ID)
	}
	if len(s.Media) == 0 {
		errorf("media is required")
	}
	for _, m := range s.Media {
		if !slices.Contains(mediaKinds, m) {
			errorf("media %q must be one of %s", m, strings.Join(mediaKinds, ", "))
		}
	}
	for _, r := range s.AspectRatios {
		if _, ok := parseRatio(r); !ok || !ratioPattern.MatchString(r) {
			errorf("aspect ratio %q must look like 9:16", r)
		}
	}
	if len(s.Size) != 0 && (len(s.Size) != 2 || s.Size[0] < 1 || s.Size[1] < 1) {
		errorf("size must be [width, height] in pixels")
	}
	if len(s.Size) == 2 && s.Size[0] > 0 && s.Size[1] > 0 && !s.MatchesRatio(s.Size[0], s.Size[1]) {
		errorf("size %dx%d is none of its aspect ratios", s.Size[0], s.Size[1])
	}
	for _, name := range sortedKeys(s.Text) {
		limit := s.Text[name]
		if limit.Hard < 0 || limit.Truncates < 0 || (limit.Hard == 0 && limit.Truncates == 0) {
			errorf("text field %q needs a positive hard or truncates limit", name)
		}
		if limit.FullWidth < 0 {
			errorf("text field %q: full_width must be 1 or more", name)
		}
	}
	if s.Name != nil && s.Name.MaxLength < 1 {
		errorf("name.max_length must be 1 or more")
	}
	if s.Verified && len(s.Sources) == 0 {
		errorf("a verified spec lists the sources it was checked against")
	}

	if diags.HasErrors() {
		return nil, diags
	}

	return s, diags
}

// ---- Sets ----

// Pin is the targets release a project uses.
type Pin struct {
	Source  string `json:"source"`
	Version string `json:"version"`

	// Digest covers every spec file of the release, so a release that
	// changes after it was first used is caught.
	Digest string `json:"digest"`
}

func (p Pin) String() string {
	return p.Source + "@" + p.Version
}

// Set is every spec a project can use, by target ID.
type Set struct {
	Specs map[string]*Spec

	// Pin is the release the set was read from; nil when the project pins none.
	Pin *Pin
}

// Get returns a target's spec.
func (s *Set) Get(id string) (*Spec, bool) {
	if s == nil {
		return nil, false
	}

	spec, ok := s.Specs[id]

	return spec, ok
}

// Override adds specs, replacing any with the same ID.
func (s *Set) Override(specs []*Spec) {
	if s.Specs == nil {
		s.Specs = map[string]*Spec{}
	}

	for _, spec := range specs {
		s.Specs[spec.ID] = spec
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	return keys
}
