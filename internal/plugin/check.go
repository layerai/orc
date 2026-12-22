package plugin

import (
	"slices"
	"strings"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/routes"
	"github.com/layerai/orc/internal/spec"
)

// CheckRoutes reports routes that send work to a plugin that does not do it:
// a recipe outside a generator's recipes, a target outside a publisher's
// targets, or a plugin used for a type it does not implement.
func CheckRoutes(p *project.Project, plugins map[string]*Description) diag.Diags {
	var diags diag.Diags

	doc := p.Doc
	errorf := func(format string, args ...any) {
		diags.Errorf(doc.Pos.File, doc.Pos.Line, format, args...)
	}

	implements := func(name, kind string) bool {
		d, ok := plugins[name]
		return ok && slices.Contains(d.Types, kind)
	}

	// Annotation domains some declared generator reads; an annotation outside
	// them is likely a typo, since nothing reads it.
	read := map[string]bool{}
	for _, d := range plugins {
		if d.Generator != nil {
			for _, domain := range d.Generator.Annotations {
				read[domain] = true
			}
		}
	}

	// Assets: the routed plugin must provide the recipe.
	for _, name := range project.Sorted(p.Assets) {
		a := p.Assets[name]

		for _, key := range project.Sorted(a.Spec.Annotations) {
			if domain, ok := spec.AnnotationDomain(key); ok && !read[domain] {
				diags.Warnf(a.Doc.Pos.File, a.Doc.Pos.Line, "%s: annotation %s is read by none of the project's plugins", a.Doc.Address(), key)
			}
		}

		route, _, ok := routes.Match(p.Spec.Routes.Generate, a.Spec.Recipe)
		plugin := route.Plugin
		if !ok || plugin == project.PluginPlaceholder {
			continue
		}

		if !implements(plugin, "generator") {
			diags.Errorf(a.Doc.Pos.File, a.Doc.Pos.Line, "%s: recipe %s is routed to %s, which is not a generator", a.Doc.Address(), a.Spec.Recipe, plugin)
			continue
		}

		info := plugins[plugin].Generator
		if a.Spec.Review != "" && (info == nil || !info.Review) {
			diags.Errorf(a.Doc.Pos.File, a.Doc.Pos.Line, "%s: asks for a review, but recipe %s is routed to %s, which runs none (its describe does not set generator.review)", a.Doc.Address(), a.Spec.Recipe, plugin)
		}
		if !matchesAny(info.Recipes, a.Spec.Recipe) {
			diags.Errorf(a.Doc.Pos.File, a.Doc.Pos.Line, "%s: recipe %s is routed to %s, which provides only %s", a.Doc.Address(), a.Spec.Recipe, plugin, strings.Join(info.Recipes, ", "))
			continue
		}

		// A plugin may serve models it does not list, such as a trained
		// model's ID, so an unlisted model is a warning.
		if models, _, listed := routes.Match(info.Models, a.Spec.Recipe); route.Model != "" && listed && !slices.Contains(models, route.Model) {
			diags.Warnf(a.Doc.Pos.File, a.Doc.Pos.Line, "%s: recipe %s is routed to %s with model %s, which it does not list for the recipe (it lists %s)", a.Doc.Address(), a.Spec.Recipe, plugin, route.Model, strings.Join(models, ", "))
		}
	}

	// Imports: an imported asset's generator must import.
	for _, name := range project.Sorted(p.Imports) {
		im := p.Imports[name]

		address, _ := project.SplitInstance(im.Spec.To)
		ref, err := spec.ParseRef(address, "")
		if err != nil || ref.Kind != spec.KindAsset {
			continue
		}
		a, ok := p.Assets[ref.Name]
		if !ok {
			continue
		}

		route, _, _ := routes.Match(p.Spec.Routes.Generate, a.Spec.Recipe)
		if d, ok := plugins[route.Plugin]; ok && (d.Generator == nil || !d.Generator.Import) {
			diags.Errorf(im.Doc.Pos.File, im.Doc.Pos.Line, "%s: %s is built by %s, which cannot import (its describe does not set generator.import)", im.Doc.Address(), im.Spec.To, route.Plugin)
		}
	}

	// Deliverables: the publisher must ship to the target.
	for _, name := range project.Sorted(p.Deliverables) {
		d := p.Deliverables[name]

		for _, target := range deliverableTargets(d.Spec.Target, d.Spec.Matrix) {
			publisher := d.Spec.PublishWith
			if publisher == "" {
				publisher, _, _ = routes.Match(p.Spec.Routes.Publish, target)
			}
			if publisher == "" || publisher == project.PluginCore {
				continue
			}

			if !implements(publisher, "publisher") {
				diags.Errorf(d.Doc.Pos.File, d.Doc.Pos.Line, "%s: target %s is published by %s, which is not a publisher", d.Doc.Address(), target, publisher)
				continue
			}

			if info := plugins[publisher].Publisher; info == nil || !matchesAny(info.Targets, target) {
				diags.Errorf(d.Doc.Pos.File, d.Doc.Pos.Line, "%s: %s does not publish to %s", d.Doc.Address(), publisher, target)
			}
		}
	}

	// The rest of the routes and the storage.
	if judge := p.Spec.Routes.Judge; judge.Plugin != "" && judge.Plugin != project.PluginPlaceholder {
		if !implements(judge.Plugin, "judge") {
			errorf("routes.judge names %s, which is not a judge", judge.Plugin)
		} else if info := plugins[judge.Plugin].Judge; judge.Model != "" && info != nil && len(info.Models) > 0 && !slices.Contains(info.Models, judge.Model) {
			// As for generators, a judge may serve models it does not list.
			diags.Warnf(doc.Pos.File, doc.Pos.Line, "routes.judge names model %s, which %s does not list (it lists %s)", judge.Model, judge.Plugin, strings.Join(info.Models, ", "))
		}
	}

	for scheme, plugin := range p.Spec.Routes.Feeds {
		if plugin == project.PluginCore {
			continue
		}
		if !implements(plugin, "feed") {
			errorf("routes.feeds[%q] names %s, which is not a feed plugin", scheme, plugin)
		} else if info := plugins[plugin].Feed; info == nil || !slices.Contains(info.Schemes, scheme) {
			errorf("routes.feeds[%q] names %s, which does not resolve %s", scheme, plugin, scheme)
		}
	}

	for _, pattern := range project.Sorted(p.Spec.Routes.Metrics) {
		if plugin := p.Spec.Routes.Metrics[pattern]; !implements(plugin, "metrics") {
			errorf("routes.metrics[%q] names %s, which is not a metrics plugin", pattern, plugin)
		}
	}

	if storage := p.Spec.Storage; storage != project.StorageLocal && !implements(storage, "storage") {
		errorf("storage %s is not a storage plugin", storage)
	}

	return diags
}

// matchesAny reports whether any route-style pattern (image.*, *) covers key.
func matchesAny(patterns []string, key string) bool {
	table := make(map[string]string, len(patterns))
	for _, pattern := range patterns {
		table[pattern] = "x"
	}

	_, _, ok := routes.Match(table, key)

	return ok
}

// deliverableTargets lists a deliverable's targets: its target field, or its
// target matrix axis.
func deliverableTargets(target string, matrix spec.Matrix) []string {
	if target != "" {
		return []string{target}
	}

	for _, axis := range matrix {
		if axis.Name == "target" {
			return axis.Values
		}
	}

	return nil
}
