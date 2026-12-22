package spec

import (
	"fmt"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ---- Project ----

// Project is the root document: plugins, storage, routing and the variant space.
type Project struct {
	Plugins map[string]PluginRef `yaml:"plugins"`
	Storage string               `yaml:"storage"`
	State   State                `yaml:"state"`
	Routes  Routes               `yaml:"routes"`
	Locales []string             `yaml:"locales"`
	Axes    map[string][]string  `yaml:"axes"`
	Targets TargetsRef           `yaml:"targets"`
	Naming  Naming               `yaml:"naming"`
}

// Naming is the convention published deliverables are named by: the fields
// a creative name is made of, in order, joined by a separator. Metrics come
// back by name, so the name is how they are matched to what was published.
type Naming struct {
	Separator string   `yaml:"separator"`
	Fields    []string `yaml:"fields"`

	// Networks replaces the fields or separator for targets on a network.
	Networks map[string]NamingOverride `yaml:"networks"`
}

// NamingOverride is a network's own fields or separator; what it leaves
// empty comes from the project's convention.
type NamingOverride struct {
	Separator string   `yaml:"separator"`
	Fields    []string `yaml:"fields"`
}

// State says where the project's state lives: a store type built into orc,
// and that store's own settings beside it.
type State struct {
	Type     string         `yaml:"type"`
	Settings map[string]any `yaml:",inline"`
}

// UnmarshalYAML also reads a bare type, state: local.
func (s *State) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		return node.Decode(&s.Type)
	}

	type plain State
	return node.Decode((*plain)(s))
}

// TargetsRef pins the release of target specs the project's deliverables are
// conformed and linted against.
type TargetsRef struct {
	// Source is the repository, owner/name; layerai/orc-targets by default.
	Source  string `yaml:"source"`
	Version string `yaml:"version"`
}

// PluginRef declares a plugin the project uses, under a local name. A plugin
// comes from a GitHub repository's releases (source, version) or, while it is
// being developed, from a local .wasm file (path).
type PluginRef struct {
	Source  string         `yaml:"source"`
	Version string         `yaml:"version"`
	Path    string         `yaml:"path"`
	Config  map[string]any `yaml:"config"`
}

// Routes says which plugin does which work.
type Routes struct {
	// Generate maps recipe patterns (image.*, video.lip_sync, *) to the
	// generator that makes them, and optionally the model it makes them with.
	Generate map[string]Route `yaml:"generate"`

	// Judge names the plugin that runs model-judged tests, and optionally
	// the model it judges with.
	Judge Route `yaml:"judge"`

	// Publish maps target patterns (meta.*, liveops.banner) to plugins.
	Publish map[string]string `yaml:"publish"`

	// Feeds maps URI scheme prefixes (layer://) to plugins.
	Feeds map[string]string `yaml:"feeds"`

	// Metrics maps target patterns (meta.*, applovin.*) to the metrics
	// plugins orc metrics import asks about the creatives published there.
	Metrics map[string]string `yaml:"metrics"`
}

// UnmarshalYAML reads the routes, refusing unknown keys.
func (r *Routes) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		allowed, _ := yamlKeys(reflect.TypeOf(*r))
		for i := 0; i+1 < len(node.Content); i += 2 {
			if key := node.Content[i]; !allowed[key.Value] {
				return fmt.Errorf("line %d: unknown routes field %q%s (known: %s)", key.Line, key.Value, renamedHint(key.Value, allowed), strings.Join(sortedKeys(allowed), ", "))
			}
		}
	}

	type plain Routes
	return node.Decode((*plain)(r))
}

// Route names the plugin that does a piece of work and, optionally, the
// model it uses: the generator for the recipes a generate pattern matches,
// or the judge. Written as a bare plugin name ("image.*": layer) or as a map
// ("image.*": {plugin: layer, model: flux-1.1-pro}). The model is opaque to
// orc: the plugin receives it with every request.
type Route struct {
	Plugin string `yaml:"plugin"`
	Model  string `yaml:"model"`
}

// UnmarshalYAML reads a bare plugin name or a map, refusing unknown keys.
func (r *Route) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		return node.Decode(&r.Plugin)

	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			if key := node.Content[i]; key.Value != "plugin" && key.Value != "model" {
				return fmt.Errorf("line %d: unknown route field %q (known: model, plugin)", key.Line, key.Value)
			}
		}

		type plain Route
		return node.Decode((*plain)(r))
	}

	return fmt.Errorf("line %d: a route must be a plugin name or a map of plugin and model", node.Line)
}

// ---- Inputs ----

// Entity is an identity every generation that uses it must stay consistent with.
type Entity struct {
	Type    string   `yaml:"type"`
	Refs    Refs     `yaml:"refs"`
	Palette []string `yaml:"palette"`
	Prompt  string   `yaml:"prompt"`
}

// EntityTypes are the entity types a document may declare.
var EntityTypes = []string{"character", "object", "scene", "animation", "general", "brand"}

// Material is raw files that specific nodes consume.
type Material struct {
	Files StringList `yaml:"files"`
}

// Copy is one piece of text in every locale it exists in.
type Copy struct {
	Text map[string]string `yaml:"text"`
}

// Feed is an external source that changes on its own; builds use a pinned snapshot.
type Feed struct {
	Source      string `yaml:"source"`
	Use         string `yaml:"use"`
	OnChange    string `yaml:"on_change"`
	AutoPublish bool   `yaml:"auto_publish"`
}

// FeedUses and FeedPolicies are the values Feed.Use and Feed.OnChange take.
var (
	FeedUses     = []string{"inspiration", "facts"}
	FeedPolicies = []string{"pin", "propose", "follow"}
)

// ---- Outputs ----

// Asset is an intermediate output: made once, used by other nodes, never shipped.
type Asset struct {
	Recipe string     `yaml:"recipe"`
	Prompt string     `yaml:"prompt"`
	Uses   StringList `yaml:"uses"`
	From   StringList `yaml:"from"`
	Text   string     `yaml:"text"`
	Per    string     `yaml:"per"`

	// Annotations are settings for one generator, keyed by the domain the
	// generator reads (fal.ai/model: bytedance/seedance-2.5). orc passes them
	// through without reading them; a node's hash covers only the annotations
	// of the plugin its recipe is routed to, so they stay out of the JSON form
	// the hash would otherwise see.
	Annotations map[string]string `yaml:"annotations" json:"-"`

	// Review asks for a person to approve the asset before anything is built
	// from it (approve), and ReviewTimeout how long a review may wait before
	// it is canceled, like 72h. Neither is in the hash: they decide who signs
	// off on the output, not what it is.
	Review        string `yaml:"review" json:"-"`
	ReviewTimeout string `yaml:"review_timeout" json:"-"`

	// Params holds every other field, passed to the generator as recipe parameters.
	Params map[string]any `yaml:",inline"`
}

// Deliverable is what ships: one output per matrix cell, each fixed to one target.
type Deliverable struct {
	From        StringList `yaml:"from"`
	Target      string     `yaml:"target"`
	Matrix      Matrix     `yaml:"matrix"`
	PublishFrom string     `yaml:"publish_from"`
	ExpiresWith string     `yaml:"expires_with"`
	PublishWith string     `yaml:"publish_with"`

	// Text maps the target's text fields (primary_text, headline) to the
	// copy that fills them, in the cell's locale.
	Text map[string]string `yaml:"text"`
}

// Test is an assertion over outputs.
type Test struct {
	Type     string            `yaml:"type"`
	Entity   string            `yaml:"entity"`
	Selector map[string]string `yaml:"selector"`
	Assert   string            `yaml:"assert"`
}

// TestTypes are the built-in test types. Checks against a target's spec are
// not a test type: lint runs them on every deliverable.
var TestTypes = []string{"brand", "policy"}

// ---- State declarations ----

// Import adopts something that already exists into the state, so orc manages
// it instead of making it again. To names an asset instance, whose ID is the
// one the generator its route names knows it by, or a deliverable instance,
// whose ID is what its publisher published it as.
type Import struct {
	To string `yaml:"to"`
	ID string `yaml:"id"`
}

// Moved says a document was renamed: what the state records under From now
// belongs to To. It carries over only what the rename did not change.
type Moved struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

// ---- Field shapes ----

// StringList accepts a single string or a list of strings.
type StringList []string

func (s *StringList) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		*s = StringList{node.Value}
		return nil

	case yaml.SequenceNode:
		var values []string
		if err := node.Decode(&values); err != nil {
			return err
		}
		*s = values
		return nil
	}

	return fmt.Errorf("line %d: expected a string or a list of strings", node.Line)
}

// Refs is an entity's reference files: a list, or a map from view (front, back) to file.
type Refs struct {
	Files []string
	Views map[string]string
}

func (r *Refs) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.SequenceNode:
		return node.Decode(&r.Files)

	case yaml.MappingNode:
		return node.Decode(&r.Views)
	}

	return fmt.Errorf("line %d: refs must be a list of files or a map of view to file", node.Line)
}

// All returns every reference file path, views in key order then the list.
func (r Refs) All() []string {
	paths := make([]string, 0, len(r.Files)+len(r.Views))
	for _, view := range sortedKeys(r.Views) {
		paths = append(paths, r.Views[view])
	}

	return append(paths, r.Files...)
}

// Axis is one matrix axis: a list of values, or a reference such as project.locales.
type Axis struct {
	Name   string
	Values []string
	Ref    string
	Line   int
}

// Matrix is a deliverable's axes, in the order written.
type Matrix []Axis

func (m *Matrix) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: matrix must map axis names to values", node.Line)
	}

	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		axis := Axis{Name: key.Value, Line: key.Line}

		switch value.Kind {
		case yaml.ScalarNode:
			axis.Ref = value.Value
		case yaml.SequenceNode:
			if err := value.Decode(&axis.Values); err != nil {
				return err
			}
		default:
			return fmt.Errorf("line %d: axis %q must be a list of values or a reference", value.Line, key.Value)
		}

		*m = append(*m, axis)
	}

	return nil
}
