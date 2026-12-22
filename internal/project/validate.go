package project

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/naming"
	"github.com/layerai/orc/internal/routes"
	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/statestore"
	"github.com/layerai/orc/internal/targets"
)

var (
	recipePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-z][a-z0-9_.]*$`)
	sourcePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	targetPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-z][a-z0-9_.]*$`)
	fieldPattern  = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

var reservedPlugins = []string{PluginCore, PluginPlaceholder, StorageLocal}

// Validate checks a project's references, values and routes.
func Validate(p *Project) diag.Diags {
	v := &validator{p: p}

	v.project()
	v.entities()
	v.materials()
	v.copies()
	v.feeds()
	v.assets()
	v.localTargets()
	v.deliverables()
	v.tests()
	v.imports()
	v.moves()

	return v.diags
}

type validator struct {
	p     *Project
	diags diag.Diags
}

func (v *validator) errorf(doc *spec.Document, format string, args ...any) {
	v.diags.Errorf(doc.Pos.File, doc.Pos.Line, "%s: %s", doc.Address(), fmt.Sprintf(format, args...))
}

func (v *validator) warnf(doc *spec.Document, format string, args ...any) {
	v.diags.Warnf(doc.Pos.File, doc.Pos.Line, "%s: %s", doc.Address(), fmt.Sprintf(format, args...))
}

// ---- Project ----

func (v *validator) project() {
	doc, s := v.p.Doc, v.p.Spec

	for _, name := range Sorted(s.Plugins) {
		plugin := s.Plugins[name]

		if slices.Contains(reservedPlugins, name) {
			v.errorf(doc, "plugin name %q is reserved for the engine's built-ins", name)
		}
		switch {
		case plugin.Source != "" && plugin.Path != "":
			v.errorf(doc, "plugin %q sets both source and path; use one", name)
		case plugin.Path != "":
			if plugin.Version != "" {
				v.errorf(doc, "plugin %q has a path, so version does not apply", name)
			}
			if _, err := os.Stat(v.p.DocPath(doc, plugin.Path)); err != nil {
				v.errorf(doc, "plugin %q: %s not found (paths are relative to %s)", name, plugin.Path, doc.Pos.File)
			}
		case !sourcePattern.MatchString(plugin.Source):
			v.errorf(doc, "plugin %q needs a source like owner/name, or a path to a .wasm file, got %q", name, plugin.Source)
		}
	}

	if s.Storage != StorageLocal && !v.isPlugin(s.Storage) {
		v.errorf(doc, "storage %q is neither local nor a declared plugin", s.Storage)
	}

	if err := statestore.Check(s.State); err != nil {
		v.errorf(doc, "state: %v", err)
	} else if s.State.Type != statestore.Local && s.Storage == StorageLocal {
		v.warnf(doc, "the state is shared through %s, but outputs stay in the local storage: other builders will see records of outputs they cannot read", s.State.Type)
	}

	generate := make(map[string]string, len(s.Routes.Generate))
	for _, pattern := range Sorted(s.Routes.Generate) {
		if route := s.Routes.Generate[pattern]; route.Plugin == "" {
			v.errorf(doc, "routes.generate[%q] names no plugin", pattern)
		} else {
			generate[pattern] = route.Plugin
		}
	}
	v.routeTable(doc, "generate", generate, true)
	v.routeTable(doc, "publish", s.Routes.Publish, false)
	v.routeTable(doc, "feeds", s.Routes.Feeds, false)
	v.routeTable(doc, "metrics", s.Routes.Metrics, false)

	if s.Targets.Version == "" && s.Targets.Source != "" {
		v.errorf(doc, "targets.version is required: the release of %s to use", s.Targets.Source)
	}
	if s.Targets.Version != "" && !targets.ValidVersion(s.Targets.Version) {
		v.errorf(doc, "targets.version %q must be an exact release, such as 0.1.0", s.Targets.Version)
	}
	if s.Targets.Source != "" && !targets.ValidSource(s.Targets.Source) {
		v.errorf(doc, "targets.source %q must look like owner/name", s.Targets.Source)
	}

	switch judge := s.Routes.Judge; {
	case judge.Plugin == "" && judge.Model != "":
		v.errorf(doc, "routes.judge names no plugin")
	case judge.Plugin != "" && judge.Plugin != PluginPlaceholder && !v.isPlugin(judge.Plugin):
		v.errorf(doc, "routes.judge names %q, which is not a declared plugin", judge.Plugin)
	}

	if len(s.Locales) == 0 {
		v.warnf(doc, "no locales declared; copy and per-locale assets need at least one")
	}

	if _, ok := s.Axes["locale"]; ok {
		v.errorf(doc, "locale is a built-in axis; list locales under locales, not axes")
	}
	if _, ok := s.Axes["target"]; ok {
		v.errorf(doc, "target is a built-in axis; list targets on each deliverable")
	}

	v.naming()
}

func (v *validator) naming() {
	doc, n := v.p.Doc, v.p.Spec.Naming

	check := func(where, sep string, fields []string) {
		if sep != "" && !slices.Contains(naming.Separators, sep) {
			v.errorf(doc, "%s.separator %q must be one of %s", where, sep, strings.Join(naming.Separators, " "))
		}

		versions := 0
		for _, field := range fields {
			if err := naming.CheckField(field); err != nil {
				v.errorf(doc, "%s.fields: %v", where, err)
				continue
			}
			if field == naming.FieldVersion {
				versions++
			}
			if axis, ok := strings.CutPrefix(field, naming.PrefixAxis); ok && axis != "target" {
				if _, declared := v.p.AxisValues(axis); !declared {
					v.errorf(doc, "%s.fields: %s is not a declared axis", where, axis)
				}
			}
		}
		if versions > 1 {
			v.errorf(doc, "%s.fields lists version more than once", where)
		}
	}

	check("naming", n.Separator, n.Fields)
	for _, network := range Sorted(n.Networks) {
		check("naming.networks."+network, n.Networks[network].Separator, n.Networks[network].Fields)
	}
}

func (v *validator) routeTable(doc *spec.Document, table string, entries map[string]string, allowPlaceholder bool) {
	for _, pattern := range Sorted(entries) {
		plugin := entries[pattern]

		switch {
		case plugin == PluginCore && table != "generate" && table != "metrics":
		case plugin == PluginPlaceholder && allowPlaceholder:
		case v.isPlugin(plugin):
		default:
			v.errorf(doc, "routes.%s[%q] names %q, which is not a declared plugin", table, pattern, plugin)
		}

		if table != "feeds" && !routes.ValidPattern(pattern) {
			v.errorf(doc, "routes.%s pattern %q must be *, a name, or a prefix ending in .*", table, pattern)
		}
	}
}

func (v *validator) isPlugin(name string) bool {
	_, ok := v.p.Spec.Plugins[name]
	return ok
}

// ---- Inputs ----

func (v *validator) entities() {
	for _, name := range Sorted(v.p.Entities) {
		e := v.p.Entities[name]

		if !slices.Contains(spec.EntityTypes, e.Spec.Type) {
			v.errorf(e.Doc, "type %q must be one of %s", e.Spec.Type, strings.Join(spec.EntityTypes, ", "))
		}

		for _, path := range e.Spec.Refs.All() {
			if _, err := os.Stat(v.p.DocPath(e.Doc, path)); err != nil {
				v.errorf(e.Doc, "reference file %q not found (paths are relative to %s)", path, e.Doc.Pos.File)
			}
		}
	}
}

func (v *validator) materials() {
	for _, name := range Sorted(v.p.Materials) {
		m := v.p.Materials[name]

		if len(m.Spec.Files) == 0 {
			v.errorf(m.Doc, "files is required")
		}

		for _, pattern := range m.Spec.Files {
			matches, err := filepath.Glob(v.p.DocPath(m.Doc, pattern))
			if err != nil {
				v.errorf(m.Doc, "files pattern %q is invalid: %v", pattern, err)
			} else if len(matches) == 0 {
				v.warnf(m.Doc, "files pattern %q matches nothing yet", pattern)
			}
		}
	}
}

func (v *validator) copies() {
	for _, name := range Sorted(v.p.Copies) {
		c := v.p.Copies[name]

		for _, locale := range Sorted(c.Spec.Text) {
			if !slices.Contains(v.p.Spec.Locales, locale) {
				v.warnf(c.Doc, "locale %q is not in the project's locales", locale)
			}
		}
	}
}

func (v *validator) feeds() {
	for _, name := range Sorted(v.p.Feeds) {
		f := v.p.Feeds[name]

		if f.Spec.Source == "" {
			v.errorf(f.Doc, "source is required")
		} else {
			v.schemeClaimed(f.Doc, f.Spec.Source)
		}

		if !slices.Contains(spec.FeedUses, f.Spec.Use) {
			v.errorf(f.Doc, "use %q must be one of %s", f.Spec.Use, strings.Join(spec.FeedUses, ", "))
		}
		if !slices.Contains(spec.FeedPolicies, f.Spec.OnChange) {
			v.errorf(f.Doc, "on_change %q must be one of %s", f.Spec.OnChange, strings.Join(spec.FeedPolicies, ", "))
		}
		if f.Spec.AutoPublish && f.Spec.OnChange != "follow" {
			v.warnf(f.Doc, "auto_publish only acts when on_change is follow")
		}
	}
}

// schemeClaimed checks that a URI's scheme has someone to resolve it: the
// core for http(s) and file, a routes.feeds entry for anything else.
func (v *validator) schemeClaimed(doc *spec.Document, uri string) {
	scheme, _, ok := strings.Cut(uri, "://")
	if !ok {
		return
	}

	if slices.Contains([]string{"http", "https", "file"}, scheme) {
		return
	}

	if _, ok := v.p.Spec.Routes.Feeds[scheme+"://"]; !ok {
		v.errorf(doc, "%s:// is not claimed by any plugin: add routes.feeds[%q] naming the plugin that resolves it", scheme, scheme+"://")
	}
}

// ---- Outputs ----

func (v *validator) assets() {
	for _, name := range Sorted(v.p.Assets) {
		a := v.p.Assets[name]

		for _, key := range Sorted(a.Spec.Annotations) {
			if _, ok := spec.AnnotationDomain(key); !ok {
				v.errorf(a.Doc, "annotation %q must be a domain and a name, like fal.ai/model", key)
			}
		}

		switch a.Spec.Review {
		case "", spec.ReviewApprove:
		default:
			v.errorf(a.Doc, "review %q is not a review orc knows: use approve", a.Spec.Review)
		}
		if a.Spec.ReviewTimeout != "" {
			if a.Spec.Review == "" {
				v.errorf(a.Doc, "review_timeout is set, but the asset asks for no review")
			}
			if _, err := spec.ParseReviewTimeout(a.Spec.ReviewTimeout); err != nil {
				v.errorf(a.Doc, "review_timeout: %v", err)
			}
		}

		if !recipePattern.MatchString(a.Spec.Recipe) {
			v.errorf(a.Doc, "recipe %q must name a task like image.key_art", a.Spec.Recipe)
		} else if route, _, ok := routes.Match(v.p.Spec.Routes.Generate, a.Spec.Recipe); !ok {
			v.errorf(a.Doc, "no generate route matches recipe %q: add one to routes.generate in the project", a.Spec.Recipe)
		} else if route.Plugin == PluginPlaceholder && a.Spec.Review != "" {
			v.errorf(a.Doc, "asks for a review, but recipe %s is routed to the placeholder, which runs none", a.Spec.Recipe)
		}

		for _, raw := range a.Spec.Uses {
			v.ref(a.Doc, raw, spec.KindEntity, spec.KindEntity)
		}
		for _, raw := range a.Spec.From {
			v.ref(a.Doc, raw, spec.KindAsset, spec.KindAsset, spec.KindMaterial, spec.KindFeed)
		}
		if a.Spec.Text != "" {
			v.ref(a.Doc, a.Spec.Text, spec.KindCopy, spec.KindCopy)
		}

		if a.Spec.Per != "" {
			if _, ok := v.p.AxisValues(a.Spec.Per); !ok {
				v.errorf(a.Doc, "per %q is not locale or a declared axis", a.Spec.Per)
			}
		}

		if a.Spec.Per == "locale" && a.Spec.Text != "" {
			v.copyCoversLocales(a.Doc, a.Spec.Text)
		}
	}
}

func (v *validator) copyCoversLocales(doc *spec.Document, raw string) {
	ref, err := spec.ParseRef(raw, spec.KindCopy)
	if err != nil {
		return
	}

	c, ok := v.p.Copies[ref.Name]
	if !ok {
		return
	}

	for _, locale := range v.p.Spec.Locales {
		if _, ok := c.Spec.Text[locale]; !ok {
			v.errorf(doc, "%s has no %q text, and this asset is built per locale", ref.Address(), locale)
		}
	}
}

func (v *validator) localTargets() {
	seen := map[string]*targets.Spec{}

	for _, t := range v.p.LocalTargets {
		if first, dup := seen[t.ID]; dup {
			v.diags.Errorf(t.File, t.Line, "target %s is already defined at %s", t.ID, first.Origin)
			continue
		}
		seen[t.ID] = t
	}
}

func (v *validator) deliverables() {
	for _, name := range Sorted(v.p.Deliverables) {
		d := v.p.Deliverables[name]

		if len(d.Spec.From) == 0 {
			v.errorf(d.Doc, "from is required: the assets this deliverable is made from")
		}
		for _, raw := range d.Spec.From {
			v.ref(d.Doc, raw, spec.KindAsset, spec.KindAsset, spec.KindMaterial)
		}

		v.matrix(d)
		v.deliverableText(d)

		if d.Spec.PublishFrom != "" {
			v.ref(d.Doc, d.Spec.PublishFrom, "", spec.KindFeed)
		}
		if d.Spec.ExpiresWith != "" {
			v.ref(d.Doc, d.Spec.ExpiresWith, "", spec.KindFeed)
		}
		if d.Spec.PublishWith != "" && !v.isPlugin(d.Spec.PublishWith) && d.Spec.PublishWith != PluginCore {
			v.errorf(d.Doc, "publish_with names %q, which is not a declared plugin", d.Spec.PublishWith)
		}
	}
}

func (v *validator) matrix(d *Item[spec.Deliverable]) {
	hasTargetAxis := false

	for _, axis := range d.Spec.Matrix {
		if axis.Name == "target" {
			hasTargetAxis = true
			if axis.Ref != "" {
				v.errorf(d.Doc, "the target axis must list targets")
			}
			for _, target := range axis.Values {
				v.target(d.Doc, target)
			}
			continue
		}

		allowed, declared := v.p.AxisValues(axis.Name)
		if !declared {
			v.errorf(d.Doc, "matrix axis %q is not declared: add it to the project's axes", axis.Name)
			continue
		}

		values := axis.Values
		if axis.Ref != "" {
			resolved, err := ResolveAxisRef(v.p, axis.Ref)
			if err != nil {
				v.errorf(d.Doc, "matrix axis %q: %v", axis.Name, err)
				continue
			}
			values = resolved
		}

		if len(values) == 0 {
			v.errorf(d.Doc, "matrix axis %q has no values", axis.Name)
		}
		for _, value := range values {
			if !slices.Contains(allowed, value) {
				v.errorf(d.Doc, "matrix axis %q has value %q, which the project does not declare", axis.Name, value)
			}
		}
	}

	switch {
	case hasTargetAxis && d.Spec.Target != "":
		v.errorf(d.Doc, "set target or a target matrix axis, not both")
	case !hasTargetAxis && d.Spec.Target == "":
		v.errorf(d.Doc, "a deliverable needs a target, or a target matrix axis")
	case d.Spec.Target != "":
		v.target(d.Doc, d.Spec.Target)
	}
}

// deliverableText checks that each text field names copy that exists in every
// locale the deliverable ships in.
func (v *validator) deliverableText(d *Item[spec.Deliverable]) {
	if len(d.Spec.Text) == 0 {
		return
	}

	locales, ok := MatrixValues(v.p, d.Spec, "locale")
	if !ok {
		v.errorf(d.Doc, "text needs a locale matrix axis, such as locale: project.locales, to pick each cell's copy")
	}

	for _, field := range Sorted(d.Spec.Text) {
		if !fieldPattern.MatchString(field) {
			v.errorf(d.Doc, "text field %q must be lowercase letters, digits or _", field)
		}

		ref, ok := v.ref(d.Doc, d.Spec.Text[field], spec.KindCopy, spec.KindCopy)
		if !ok {
			continue
		}

		c := v.p.Copies[ref.Name]
		for _, locale := range locales {
			if _, ok := c.Spec.Text[locale]; !ok {
				v.errorf(d.Doc, "text.%s: %s has no %q text, and this deliverable ships in %s", field, ref.Address(), locale, locale)
			}
		}
	}
}

// MatrixValues returns the values a deliverable's matrix gives an axis, and
// whether the matrix has that axis.
func MatrixValues(p *Project, d *spec.Deliverable, name string) ([]string, bool) {
	for _, axis := range d.Matrix {
		if axis.Name != name {
			continue
		}

		if axis.Ref != "" {
			values, _ := ResolveAxisRef(p, axis.Ref)
			return values, true
		}

		return axis.Values, true
	}

	return nil, false
}

func (v *validator) target(doc *spec.Document, target string) {
	if !targetPattern.MatchString(target) {
		v.errorf(doc, "target %q must look like network.placement, such as meta.reels", target)
	}
}

// ResolveAxisRef reads project.locales or project.axes.<name>.
func ResolveAxisRef(p *Project, raw string) ([]string, error) {
	switch {
	case raw == "project.locales":
		return p.Spec.Locales, nil
	case strings.HasPrefix(raw, "project.axes."):
		name := strings.TrimPrefix(raw, "project.axes.")
		values, ok := p.Spec.Axes[name]
		if !ok {
			return nil, fmt.Errorf("%s is not a declared axis", raw)
		}
		return values, nil
	}

	return nil, fmt.Errorf("%q must be project.locales or project.axes.<name>", raw)
}

func (v *validator) tests() {
	if len(v.p.Tests) > 0 && v.p.Spec.Routes.Judge.Plugin == "" {
		v.warnf(v.p.Doc, "the project has tests but no routes.judge to run them; route them to a judge plugin, or to placeholder")
	}

	for _, name := range Sorted(v.p.Tests) {
		t := v.p.Tests[name]

		switch {
		case t.Spec.Assert != "" && t.Spec.Type != "":
			v.errorf(t.Doc, "set type or assert, not both")
		case t.Spec.Assert == "" && !slices.Contains(spec.TestTypes, t.Spec.Type):
			v.errorf(t.Doc, "type %q must be one of %s, or write an assert instead", t.Spec.Type, strings.Join(spec.TestTypes, ", "))
		}

		if t.Spec.Type == "brand" {
			if t.Spec.Entity == "" {
				v.errorf(t.Doc, "a brand test needs entity: the brand it checks against")
			} else if ref, ok := v.ref(t.Doc, t.Spec.Entity, spec.KindEntity, spec.KindEntity); ok {
				if e := v.p.Entities[ref.Name]; e != nil && e.Spec.Type != "brand" {
					v.errorf(t.Doc, "%s is a %s, not a brand", ref.Address(), e.Spec.Type)
				}
			}
		}
	}
}

// ---- References ----

// ref checks that raw parses, is one of the allowed kinds, and exists.
func (v *validator) ref(doc *spec.Document, raw string, bare spec.Kind, allowed ...spec.Kind) (spec.Ref, bool) {
	ref, err := spec.ParseRef(raw, bare)
	if err != nil {
		v.errorf(doc, "%v", err)
		return ref, false
	}

	if !slices.Contains(allowed, ref.Kind) {
		v.errorf(doc, "%q must reference a %s", raw, kindList(allowed))
		return ref, false
	}

	if !v.exists(ref) {
		v.errorf(doc, "%s is not defined", ref.Address())
		return ref, false
	}

	return ref, true
}

func (v *validator) exists(ref spec.Ref) bool {
	var ok bool

	switch ref.Kind {
	case spec.KindEntity:
		_, ok = v.p.Entities[ref.Name]
	case spec.KindMaterial:
		_, ok = v.p.Materials[ref.Name]
	case spec.KindCopy:
		_, ok = v.p.Copies[ref.Name]
	case spec.KindFeed:
		_, ok = v.p.Feeds[ref.Name]
	case spec.KindAsset:
		_, ok = v.p.Assets[ref.Name]
	case spec.KindDeliverable:
		_, ok = v.p.Deliverables[ref.Name]
	case spec.KindTest:
		_, ok = v.p.Tests[ref.Name]
	}

	return ok
}

func kindList(kinds []spec.Kind) string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = k.Prefix()
	}

	return strings.Join(names, " or ")
}
