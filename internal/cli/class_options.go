package cli

import (
	"errors"
	"flag"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/focus"
	"github.com/Mino829/umlgen/internal/plantuml"
	"github.com/Mino829/umlgen/internal/relations"
	"github.com/Mino829/umlgen/internal/renderer"
)

type classOptions struct {
	commonOptions
	diagramFlags
	include, title                       string
	focus                                string
	direction                            string
	relationKinds                        string
	depth                                int
	hideFields, hideMethods, hidePrivate bool
	noRelations, showRelationLabels      bool
	noCache                              bool
	explain                              bool
	packageGrouping, layoutDirection     string
	skinParams                           stringList
	set                                  map[string]bool // flags given on the command line
}

// classSettings is the resolved class-diagram configuration shared by class,
// diff and watch planning.
type classSettings struct {
	cfg        config.Config
	opts       plantuml.Options
	render     renderer.Config
	loadedPath string
}

func registerClassFlags(fs *flag.FlagSet, o *classOptions) {
	o.registerOutput(fs)
	o.registerSources(fs)
	fs.StringVar(&o.include, "include", "", "")
	fs.StringVar(&o.focus, "focus", "", "")
	fs.StringVar(&o.direction, "direction", "both", "")
	fs.IntVar(&o.depth, "depth", 1, "")
	fs.StringVar(&o.relationKinds, "relations", "", "")
	fs.BoolVar(&o.hideFields, "hide-fields", false, "")
	fs.BoolVar(&o.hideMethods, "hide-methods", false, "")
	fs.BoolVar(&o.hidePrivate, "hide-private", false, "")
	fs.BoolVar(&o.noRelations, "no-relations", false, "")
	fs.BoolVar(&o.showRelationLabels, "show-relation-labels", false, "")
	fs.BoolVar(&o.noCache, "no-cache", false, "")
	fs.BoolVar(&o.explain, "explain", false, "")
	fs.StringVar(&o.packageGrouping, "package-grouping", "", "")
	fs.StringVar(&o.layoutDirection, "layout-direction", "", "")
	fs.Var(&o.skinParams, "skinparam", "")
	fs.StringVar(&o.title, "title", "", "")
	registerCommonFlags(fs, &o.commonOptions)
}

func parseClassRequest(args []string, inherited commonOptions, diff bool) (classOptions, []string, focus.Direction, error) {
	o := classOptions{commonOptions: inherited}
	fs := flag.NewFlagSet("class", flag.ContinueOnError)
	registerClassFlags(fs, &o)
	var err error
	if o.set, err = parseDiagramFlags(fs, args); err != nil {
		return o, nil, "", err
	}
	direction, err := validateClassRequest(o, fs.NArg(), diff)
	if err != nil {
		return o, nil, "", err
	}
	return o, fs.Args(), direction, nil
}

// validateClassRequest checks class flags that need no configuration, for the
// class and diff commands and for watch requests.
func validateClassRequest(o classOptions, targets int, diff bool) (focus.Direction, error) {
	if o.verbose && o.quiet {
		return "", errors.New("--verbose and --quiet cannot be used together")
	}
	if targets > 1 {
		return "", errors.New("class accepts at most one target")
	}
	if o.depth < 0 {
		return "", errors.New("--depth must be zero or greater")
	}
	if o.set["depth"] && o.focus == "" && !diff {
		return "", errors.New("--depth requires --focus")
	}
	direction, err := focus.ParseDirection(o.direction)
	if err != nil {
		return "", err
	}
	if o.direction != "both" && o.focus == "" && !diff {
		return "", errors.New("--direction requires --focus")
	}
	if diff && o.focus != "" {
		return "", errors.New("--focus cannot be combined with the diff command")
	}
	if o.noRelations && o.relationKinds != "" {
		return "", errors.New("--relations and --no-relations cannot be used together")
	}
	return direction, nil
}

// loadClassConfiguration resolves the class-diagram settings. targets reports
// that the command line, not the configuration, names the analysed sources.
func loadClassConfiguration(o classOptions, targets, diff bool) (classSettings, error) {
	var s classSettings
	var err error
	output := "class-diagram.puml"
	if diff {
		output = "change-diagram.puml"
	}
	s.cfg, s.loadedPath, err = loadConfig(o.configPath, output, suppliedPaths(o.set, targets || o.watchTargets != nil)...)
	if err != nil {
		return s, err
	}
	cfg := &s.cfg
	if s.render, err = applyDiagramFlags(o.ctx, cfg, o.diagramFlags, o.set); err != nil {
		return s, err
	}
	if o.watchExcludes != nil {
		cfg.Exclude = o.watchExcludes
	}
	if o.set["package-grouping"] {
		cfg.Layout.PackageGrouping = o.packageGrouping
	}
	if o.set["layout-direction"] {
		cfg.Layout.Direction = o.layoutDirection
	}
	if cfg.Layout.SkinParams, err = applySkinParams(cfg.Layout.SkinParams, o.skinParams); err != nil {
		return s, err
	}
	if o.hideFields {
		cfg.Members.Fields = false
	}
	if o.hideMethods {
		cfg.Members.Methods = false
	}
	if o.hidePrivate {
		cfg.Visibility.Private = false
	}
	if o.relationKinds != "" {
		enabled, err := parseRelationKinds(o.relationKinds)
		if err != nil {
			return s, err
		}
		cfg.Relations.Inheritance = enabled[relations.Inheritance]
		cfg.Relations.Implementation = enabled[relations.Implementation]
		cfg.Relations.FieldDependency = enabled[relations.Field]
		cfg.Relations.ParameterDependency = enabled[relations.Parameter]
		cfg.Relations.ReturnDependency = enabled[relations.Return]
		cfg.Relations.SupertypeArgumentDependency = enabled[relations.SupertypeArgument]
	}
	s.opts = plantuml.Options{
		Title: o.title, ShowFields: cfg.Members.Fields, ShowMethods: cfg.Members.Methods,
		ShowPrivate: cfg.Visibility.Private, ShowPublic: cfg.Visibility.Public,
		ShowProtected: cfg.Visibility.Protected, ShowPackage: cfg.Visibility.PackagePrivate,
		ShowRelations: !o.noRelations, Inheritance: cfg.Relations.Inheritance,
		Implementation: cfg.Relations.Implementation, FieldDependency: cfg.Relations.FieldDependency,
		ParamDependency: cfg.Relations.ParameterDependency, ReturnDependency: cfg.Relations.ReturnDependency,
		ShowRelationLabels: o.showRelationLabels,
		PackageGrouping:    cfg.Layout.PackageGrouping, LayoutDirection: cfg.Layout.Direction,
		SkinParams: cfg.Layout.SkinParams,

		SupertypeArgumentDependency: cfg.Relations.SupertypeArgumentDependency,
	}
	return s, s.opts.ValidateLayout()
}
