package csharp

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

const (
	projectExtension = ".csproj"
	buildProps       = "Directory.Build.props"
	buildTargets     = "Directory.Build.targets"
)

// IsProjectMetadata matches the files consulted by C# compilation binding.
func IsProjectMetadata(name string) bool {
	return strings.HasSuffix(name, projectExtension) || name == buildProps || name == buildTargets
}

// ProjectBoundary bounds both project discovery and Directory.Build lookup.
func ProjectBoundary(path, root string) string {
	return scanner.Boundary(filepath.Dir(path), root)
}

// ProjectMetadataPaths also finds sibling projects that may include a source.
// Nested worktrees have their own boundary. Never follow metadata symlinks.
func ProjectMetadataPaths(root string) []string {
	var paths []string
	_ = scanner.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() && path != root {
			if entry.Name() == ".git" {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
				return filepath.SkipDir
			}
		}
		if entry.Type().IsRegular() && IsProjectMetadata(entry.Name()) {
			paths = append(paths, path)
		}
		return nil
	})
	slices.Sort(paths)
	return paths
}

// WorkingProjects caches metadata for one analysis, not across watch runs or
// in the content-addressed source syntax cache.
type WorkingProjects struct {
	boundaries map[string]*Projects
	// outside holds referenced project files outside every boundary.
	outside map[string]*Projects
}

func (w *WorkingProjects) Bind(unit *model.SourceUnit, root string) {
	w.load(ProjectBoundary(unit.Path, root)).Bind(unit)
}

// Link adds to a bound unit the projects of other loaded boundaries that
// compile it through a literal <Compile Include>, so a source selected
// through a separate root keeps the membership its project declares.
func (w *WorkingProjects) Link(unit *model.SourceUnit) {
	for _, boundary := range slices.Sorted(maps.Keys(w.boundaries)) {
		p := w.boundaries[boundary]
		for _, project := range p.linked[unit.Path] {
			if len(unit.Compilations) == 0 {
				unit.Compilations = looseCompilations
			}
			if !slices.Contains(unit.Compilations, project) {
				unit.Compilations = append(slices.Clip(unit.Compilations), project)
				unit.ProjectWarnings = append(slices.Clip(unit.ProjectWarnings), p.warnings[project]...)
			}
		}
	}
}

// Index reads the metadata of a selected source root even when none of its
// sources is bound, so that references resolve across selected roots.
func (w *WorkingProjects) Index(root string) {
	w.load(scanner.Boundary(root, root))
}

// MSBuild XML metadata can also be UTF-16; leave decoding to the XML reader.
func readProjectMetadata(path string) ([]byte, error) {
	return scanner.ReadRegular(path, scanner.MaxSourceBytes)
}

func (w *WorkingProjects) load(boundary string) *Projects {
	projects := w.boundaries[boundary]
	if projects == nil {
		projects = NewProjects(boundary, ProjectMetadataPaths(boundary), readProjectMetadata)
		if w.boundaries == nil {
			w.boundaries = make(map[string]*Projects)
		}
		w.boundaries[boundary] = projects
	}
	return projects
}

// References returns the sorted indexed project files that project reaches
// through literal <ProjectReference> items, transitively across every loaded
// boundary and through unindexed intermediate projects, with the warnings of the projects visited on the way, so that a
// skipped reference is reported even in a project without selected sources.
func (w *WorkingProjects) References(project string) ([]string, []model.CompilationWarning) {
	boundaries := slices.Sorted(maps.Keys(w.boundaries))
	find := func(path string) (*Projects, *model.Compilation, bool) {
		for _, boundary := range boundaries {
			if p := w.boundaries[boundary]; p.compilations[path] != nil {
				return p, p.compilations[path], true
			}
		}
		p := w.unindexed(path)
		return p, p.compilations[path], false
	}
	p, _, indexed := find(project)
	if !indexed {
		return nil, nil
	}
	var references []string
	var warnings []model.CompilationWarning
	seen := map[string]bool{project: true}
	pending := slices.Clone(p.references[project])
	for len(pending) > 0 {
		reference := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[reference] {
			continue
		}
		seen[reference] = true
		if p, compilation, indexed := find(reference); compilation != nil {
			if indexed {
				references = append(references, reference)
			}
			warnings = append(warnings, p.warnings[compilation]...)
			pending = append(pending, p.references[reference]...)
		}
	}
	slices.Sort(references)
	return references, warnings
}

// unindexed reads a referenced project file outside every loaded boundary on
// its own, so that a transitive reference passes through a project whose
// sources are not selected. Only the project file itself is read.
func (w *WorkingProjects) unindexed(path string) *Projects {
	p := w.outside[path]
	if p == nil {
		p = &Projects{}
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			p = NewProjects(filepath.Dir(path), []string{path}, readProjectMetadata)
		}
		if w.outside == nil {
			w.outside = make(map[string]*Projects)
		}
		w.outside[path] = p
	}
	return p
}

// Projects indexes compilation membership within one immutable project view.
type Projects struct {
	root         string
	directories  map[string][]*model.Compilation
	includes     map[string][]*model.Compilation
	warnings     map[*model.Compilation][]model.CompilationWarning
	compilations map[string]*model.Compilation
	// linked holds literal <Compile Include> sources outside root.
	linked map[string][]*model.Compilation
	// references are the literal <ProjectReference> project files of each
	// project file, whether or not they are indexed.
	references map[string][]string
}

var looseCompilations = []*model.Compilation{{}}

// NewProjects reads each metadata file once. paths must be sorted so that
// compilations sharing a directory or linked source have a stable order.
func NewProjects(root string, paths []string, read func(string) ([]byte, error)) *Projects {
	p := &Projects{root: root}
	if len(paths) == 0 {
		return p
	}
	p.directories = make(map[string][]*model.Compilation)
	p.compilations = make(map[string]*model.Compilation)
	p.references = make(map[string][]string)
	files := make(map[string]projectFile, len(paths))
	for _, path := range paths {
		data, err := read(path)
		var file projectFile
		if err == nil {
			file, err = readProject(path, data)
		}
		if err != nil {
			file = projectFile{warnings: []model.CompilationWarning{{Path: path, Message: err.Error()}}}
		}
		files[path] = file
	}
	for _, path := range paths {
		if !strings.HasSuffix(path, projectExtension) {
			continue
		}
		directory := filepath.Dir(path)
		project := files[path]
		var ancestors []string
		for dir := directory; ; dir = filepath.Dir(dir) {
			ancestors = append(ancestors, dir)
			if dir == root || dir == filepath.Dir(dir) {
				break
			}
		}
		var inputs []projectFile
		for _, dir := range slices.Backward(ancestors) {
			if file, ok := files[filepath.Join(dir, buildProps)]; ok {
				inputs = append(inputs, file)
			}
		}
		inputs = append(inputs, project)
		for _, dir := range slices.Backward(ancestors) {
			if file, ok := files[filepath.Join(dir, buildTargets)]; ok {
				inputs = append(inputs, file)
			}
		}
		compilation := &model.Compilation{Path: path}
		var implicit bool
		var warnings []model.CompilationWarning
		for _, file := range inputs {
			warnings = append(warnings, file.warnings...)
			if file.implicit != "" {
				implicit = file.implicit == "enable" || file.implicit == "true"
			}
		}
		if len(warnings) != 0 {
			if p.warnings == nil {
				p.warnings = make(map[*model.Compilation][]model.CompilationWarning)
			}
			p.warnings[compilation] = warnings
		}
		if implicit {
			compilation.Imports = implicitImports(project.sdks)
		}
		compilation.Imports = applyUsings(compilation.Imports, inputs)
		// referenced indexes p.references[path], keeping its dedup linear.
		referenced := make(map[string]bool)
		for _, file := range inputs {
			for _, include := range file.includes {
				// MSBuild relative item paths are relative to the project,
				// including items written in imported props/targets files.
				if !filepath.IsAbs(include) {
					include = filepath.Join(directory, include)
				}
				switch {
				case !within(root, include):
					if !slices.Contains(p.linked[include], compilation) {
						if p.linked == nil {
							p.linked = make(map[string][]*model.Compilation)
						}
						p.linked[include] = append(p.linked[include], compilation)
					}
				case !slices.Contains(p.includes[include], compilation):
					if p.includes == nil {
						p.includes = make(map[string][]*model.Compilation)
					}
					p.includes[include] = append(p.includes[include], compilation)
				}
			}
			for _, reference := range file.references {
				if !filepath.IsAbs(reference) {
					reference = filepath.Join(directory, reference)
				}
				if strings.HasSuffix(reference, projectExtension) && !referenced[reference] {
					referenced[reference] = true
					p.references[path] = append(p.references[path], reference)
				}
			}
		}
		p.directories[directory] = append(p.directories[directory], compilation)
		p.compilations[path] = compilation
	}
	return p
}

// applyUsings applies the Using items of inputs to imports in order: an
// include appends an import not yet present, a remove drops every import of
// its name. Indexes keep this linear in the number of items, which only the
// size of each file bounds.
func applyUsings(imports []model.Import, inputs []projectFile) []model.Import {
	present := make(map[model.Import]bool, len(imports))
	positions := make(map[string][]int)
	for i, imported := range imports {
		present[imported] = true
		positions[imported.Name] = append(positions[imported.Name], i)
	}
	removed := make(map[int]bool)
	for _, file := range inputs {
		for _, item := range file.usings {
			if item.remove {
				for _, i := range positions[item.Name] {
					removed[i] = true
					delete(present, imports[i])
				}
				delete(positions, item.Name)
			} else if !present[item.Import] {
				present[item.Import] = true
				positions[item.Name] = append(positions[item.Name], len(imports))
				imports = append(imports, item.Import)
			}
		}
	}
	if len(removed) == 0 {
		return imports
	}
	kept := imports[:0]
	for i, imported := range imports {
		if !removed[i] {
			kept = append(kept, imported)
		}
	}
	return kept
}

func (p *Projects) Bind(unit *model.SourceUnit) {
	unit.PackagePath = unit.Package.Name
	unit.PackageContext = ""
	unit.Compilations = nil
	unit.ProjectWarnings = nil
	for directory := filepath.Dir(unit.Path); within(p.root, directory); directory = filepath.Dir(directory) {
		if projects := p.directories[directory]; len(projects) > 0 {
			unit.PackageContext, unit.Compilations = directory, projects
			break
		}
		if directory == p.root {
			break
		}
	}
	if projects := p.includes[unit.Path]; len(projects) > 0 {
		if len(unit.Compilations) == 0 {
			unit.Compilations = looseCompilations
		}
		compilations := slices.Clip(unit.Compilations)
		for _, project := range projects {
			if !slices.Contains(unit.Compilations, project) {
				compilations = append(compilations, project)
			}
		}
		unit.Compilations = compilations
	}
	for _, project := range unit.Compilations {
		if warnings := p.warnings[project]; len(warnings) != 0 {
			if unit.ProjectWarnings == nil {
				unit.ProjectWarnings = slices.Clip(warnings)
			} else {
				unit.ProjectWarnings = append(unit.ProjectWarnings, warnings...)
			}
		}
	}
}

func within(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

type usingItem struct {
	model.Import
	remove bool
}

type projectFile struct {
	sdks, includes []string
	references     []string
	implicit       string
	usings         []usingItem
	warnings       []model.CompilationWarning
}

func xmlAttribute(element xml.StartElement, name string) (string, bool) {
	for _, attr := range element.Attr {
		if attr.Name.Space == "" && attr.Name.Local == name {
			return strings.TrimSpace(attr.Value), true
		}
	}
	return "", false
}

func readProject(path string, data []byte) (projectFile, error) {
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	if len(data) >= 2 {
		var order binary.ByteOrder
		switch binary.BigEndian.Uint16(data) {
		case 0xfeff:
			order = binary.BigEndian
		case 0xfffe:
			order = binary.LittleEndian
		}
		if order != nil {
			if len(data)%2 != 0 {
				return projectFile{}, errors.New("invalid UTF-16 XML")
			}
			words := make([]uint16, (len(data)-2)/2)
			for i := range words {
				words[i] = order.Uint16(data[2+2*i:])
			}
			decoder = xml.NewDecoder(strings.NewReader(string(utf16.Decode(words))))
			decoder.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
				switch strings.ToLower(charset) {
				case "utf-16", "utf-16le", "utf-16be":
					return input, nil
				default:
					return nil, fmt.Errorf("unsupported XML encoding %q", charset)
				}
			}
		}
	}
	var file projectFile
	var stack []string
	for {
		line, _ := decoder.InputPos()
		token, err := decoder.Token()
		if err == io.EOF {
			return file, nil
		}
		if err != nil {
			return projectFile{}, err
		}
		switch element := token.(type) {
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.StartElement:
			name := element.Name.Local
			parent := ""
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			warn := func(reason string) {
				file.warnings = append(file.warnings, model.CompilationWarning{Path: path, Line: line, Message: "ignored MSBuild " + name + " (" + reason + ")"})
			}
			if _, conditional := xmlAttribute(element, "Condition"); conditional {
				relevant, err := skipConditional(decoder, parent, element)
				if err != nil {
					return projectFile{}, err
				}
				if relevant {
					warn("Condition is not evaluated")
				}
				continue
			}
			literal := func(values ...string) bool {
				for _, value := range values {
					if strings.Contains(value, "$(") {
						warn("property references are not expanded")
						return false
					}
				}
				return true
			}
			switch {
			case parent == "" && name == "Project", parent == "Project" && (name == "PropertyGroup" || name == "ItemGroup"):
				if sdk, ok := xmlAttribute(element, "Sdk"); name == "Project" && ok && literal(sdk) {
					file.sdks = appendNames(file.sdks, sdk)
				}
				stack = append(stack, name)
				continue
			case parent == "Project" && name == "Choose":
				warn("MSBuild branches are not evaluated")
			case parent == "Project" && name == "Sdk":
				sdk, _ := xmlAttribute(element, "Name")
				version, _ := xmlAttribute(element, "Version")
				if literal(sdk, version) {
					file.sdks = appendNames(file.sdks, sdk)
				}
			case parent == "PropertyGroup" && name == "ImplicitUsings":
				var value string
				if err := decoder.DecodeElement(&value, &element); err != nil {
					return projectFile{}, err
				}
				if literal(value) {
					file.implicit = strings.ToLower(strings.TrimSpace(value))
					if file.implicit == "" {
						file.implicit = "disable"
					}
				}
				continue
			case parent == "ItemGroup" && name == "Using":
				include, _ := xmlAttribute(element, "Include")
				remove, _ := xmlAttribute(element, "Remove")
				alias, _ := xmlAttribute(element, "Alias")
				static, _ := xmlAttribute(element, "Static")
				if literal(include, remove, alias, static) {
					for target := range strings.SplitSeq(include, ";") {
						if target = strings.TrimSpace(target); target != "" {
							file.usings = append(file.usings, usingItem{Import: model.Import{Name: strings.TrimPrefix(target, "global::"), Alias: alias, Wildcard: alias == "", Static: strings.EqualFold(static, "true"), Global: true}})
						}
					}
					for target := range strings.SplitSeq(remove, ";") {
						if target = strings.TrimSpace(target); target != "" {
							file.usings = append(file.usings, usingItem{Import: model.Import{Name: strings.TrimPrefix(target, "global::")}, remove: true})
						}
					}
				}
			case parent == "ItemGroup" && name == "Compile":
				file.includes = appendItems(file.includes, element, literal)
			case parent == "ItemGroup" && name == "ProjectReference":
				compiled, err := compileReference(decoder, element, literal, warn)
				if err != nil {
					return projectFile{}, err
				}
				if compiled {
					file.references = appendItems(file.references, element, literal)
				}
				continue
			}
			if err := decoder.Skip(); err != nil {
				return projectFile{}, err
			}
		}
	}
}

// appendItems appends the literal, wildcard-free paths of an item's Include.
func appendItems(items []string, element xml.StartElement, literal func(...string) bool) []string {
	include, _ := xmlAttribute(element, "Include")
	if literal(include) {
		for item := range strings.SplitSeq(include, ";") {
			if item = strings.TrimSpace(item); item != "" && !strings.ContainsAny(item, "*?") {
				items = append(items, filepath.Clean(filepath.FromSlash(strings.ReplaceAll(item, `\`, "/"))))
			}
		}
	}
	return items
}

// compileReference consumes a ProjectReference's metadata and reports whether
// its output reaches the compiler. ReferenceOutputAssembly false makes it a
// build-only reference; a conditional or non-literal value is not evaluated,
// so the reference is not proven visible.
func compileReference(decoder *xml.Decoder, element xml.StartElement, literal func(...string) bool, warn func(string)) (bool, error) {
	output, ok := xmlAttribute(element, "ReferenceOutputAssembly")
	compiled := !ok || literal(output) && !strings.EqualFold(output, "false")
	for {
		token, err := decoder.Token()
		if err != nil {
			return false, err
		}
		switch child := token.(type) {
		case xml.EndElement:
			return compiled, nil
		case xml.StartElement:
			if child.Name.Local != "ReferenceOutputAssembly" {
				if err := decoder.Skip(); err != nil {
					return false, err
				}
				continue
			}
			if _, conditional := xmlAttribute(child, "Condition"); conditional {
				warn("ReferenceOutputAssembly Condition is not evaluated")
				compiled = false
				if err := decoder.Skip(); err != nil {
					return false, err
				}
				continue
			}
			var value string
			if err := decoder.DecodeElement(&value, &child); err != nil {
				return false, err
			}
			value = strings.TrimSpace(value)
			compiled = literal(value) && !strings.EqualFold(value, "false")
		}
	}
}

// skipConditional consumes the skipped subtree and reports whether it hides
// anything the literal reader would otherwise consult.
func skipConditional(decoder *xml.Decoder, parent string, element xml.StartElement) (bool, error) {
	name := element.Name.Local
	switch {
	case parent == "Project" && name == "Sdk", parent == "PropertyGroup" && name == "ImplicitUsings", parent == "ItemGroup" && name == "Using":
		return true, decoder.Skip()
	case parent == "ItemGroup" && (name == "Compile" || name == "ProjectReference"):
		_, include := xmlAttribute(element, "Include")
		return include, decoder.Skip()
	case parent == "" && name == "Project", parent == "Project" && (name == "PropertyGroup" || name == "ItemGroup"):
		_, relevant := xmlAttribute(element, "Sdk")
		relevant = relevant && name == "Project"
		for !relevant {
			token, err := decoder.Token()
			if err != nil {
				return false, err
			}
			switch child := token.(type) {
			case xml.EndElement:
				return false, nil
			case xml.StartElement:
				relevant, err = skipConditional(decoder, name, child)
				if err != nil {
					return false, err
				}
			}
		}
		return true, decoder.Skip()
	default:
		return false, decoder.Skip()
	}
}

func appendNames(names []string, list string) []string {
	for name := range strings.SplitSeq(list, ";") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func implicitImports(sdks []string) []model.Import {
	var imports []model.Import
	add := func(names ...string) {
		for _, name := range names {
			item := model.Import{Name: name, Wildcard: true, Global: true}
			if !slices.Contains(imports, item) {
				imports = append(imports, item)
			}
		}
	}
	add("System", "System.Collections.Generic", "System.IO", "System.Linq", "System.Net.Http", "System.Threading", "System.Threading.Tasks")
	for _, sdk := range sdks {
		name, _, _ := strings.Cut(sdk, "/")
		switch strings.ToLower(name) {
		case "microsoft.net.sdk.web":
			add("System.Net.Http.Json", "Microsoft.AspNetCore.Builder", "Microsoft.AspNetCore.Hosting", "Microsoft.AspNetCore.Http", "Microsoft.AspNetCore.Routing")
			add("Microsoft.Extensions.Configuration", "Microsoft.Extensions.DependencyInjection", "Microsoft.Extensions.Hosting", "Microsoft.Extensions.Logging")
		case "microsoft.net.sdk.worker":
			add("Microsoft.Extensions.Configuration", "Microsoft.Extensions.DependencyInjection", "Microsoft.Extensions.Hosting", "Microsoft.Extensions.Logging")
		case "microsoft.net.sdk.blazorwebassembly":
			add("System.Net.Http.Json", "Microsoft.AspNetCore.Components.WebAssembly.Hosting", "Microsoft.Extensions.Configuration", "Microsoft.Extensions.DependencyInjection", "Microsoft.Extensions.Logging")
		}
	}
	return imports
}
