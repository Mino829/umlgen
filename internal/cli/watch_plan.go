package cli

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/csharp"
	"github.com/Mino829/umlgen/internal/fsidentity"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/renderer"
	"github.com/Mino829/umlgen/internal/scanner"
	"github.com/Mino829/umlgen/internal/watch"
)

// The child flag registrations remain the authority for names, arity and
// defaults; planning resolves configuration with the child's own loader.
type watchParsedOptions struct {
	diagram            string
	class              classOptions
	pkg                packageOptions
	fs                 *flag.FlagSet
	interval, debounce time.Duration
}

func parseWatchOptions(diagram string, args []string, inherited commonOptions) (watchParsedOptions, []string, error) {
	o := watchParsedOptions{diagram: diagram, interval: 500 * time.Millisecond, debounce: 250 * time.Millisecond}
	o.fs = flag.NewFlagSet("watch "+diagram, flag.ContinueOnError)
	o.fs.SetOutput(io.Discard)
	if diagram == "package" {
		o.pkg.commonOptions = inherited
		registerPackageFlags(o.fs, &o.pkg)
	} else {
		o.class.commonOptions = inherited
		registerClassFlags(o.fs, &o.class)
	}
	o.fs.DurationVar(&o.interval, "interval", o.interval, "")
	o.fs.DurationVar(&o.debounce, "debounce", o.debounce, "")
	normalized, err := normalizeDiagramArgs(args, o.fs)
	if err != nil {
		return o, nil, err
	}
	if err := o.fs.Parse(normalized); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return o, nil, err
		}
		return o, nil, cleanFlagError(err)
	}
	set := make(map[string]bool)
	o.fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	o.class.set, o.pkg.set = set, set
	return o, normalized, nil
}

func (o watchParsedOptions) common() commonOptions {
	if o.diagram == "package" {
		return o.pkg.commonOptions
	}
	return o.class.commonOptions
}

func parseWatchRequest(args []string, inherited commonOptions) (watchRequest, bool, error) {
	diagram := "class"
	args, i := watchDiagramIndex(args)
	if i >= 0 {
		switch args[i] {
		case "class", "package":
			diagram = args[i]
			args = append(args[:i:i], args[i+1:]...)
		case "sequence", "activity", "state", "component", "deployment":
			// Never reinterpret another diagram kind as a class watch target.
			return watchRequest{}, false, &watchAttemptError{code: exitArgs, err: fmt.Errorf("watch supports only class and package diagrams, not %q; to watch a directory with that name, use ./%s", args[i], args[i])}
		}
	}
	o, normalized, err := parseWatchOptions(diagram, args, inherited)
	if errors.Is(err, flag.ErrHelp) {
		return watchRequest{}, true, nil
	}
	if err != nil {
		return watchRequest{}, false, &watchAttemptError{code: exitArgs, err: err}
	}
	if err := validateWatchOptions(diagram, o); err != nil {
		return watchRequest{}, false, &watchAttemptError{code: exitArgs, err: err}
	}
	child := watchWithoutFlags(normalized, o.fs, "interval", "debounce")
	return watchRequest{diagram: diagram, args: child, common: o.common(), interval: o.interval, debounce: o.debounce}, false, nil
}

// watchDiagramIndex returns the index of the first positional argument before
// "--", using the union of class and package flags (plus watch's own) for
// arity so leading flags such as -q or --interval 1s do not hide the diagram
// kind. Short-flag clusters are expanded first, so the index refers to the
// returned arguments; it is -1 when there is no such argument.
func watchDiagramIndex(args []string) ([]string, int) {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	var class classOptions
	var packages packageOptions
	registerClassFlags(fs, &class)
	packageFlags := flag.NewFlagSet("package", flag.ContinueOnError)
	registerPackageFlags(packageFlags, &packages)
	packageFlags.VisitAll(func(f *flag.Flag) {
		if fs.Lookup(f.Name) == nil {
			fs.Var(f.Value, f.Name, f.Usage)
		}
	})
	var interval, debounce time.Duration
	fs.DurationVar(&interval, "interval", 0, "")
	fs.DurationVar(&debounce, "debounce", 0, "")
	args = expandShortFlags(args, fs, true)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return args, -1
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			return args, i
		}
		name, _, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if definition := fs.Lookup(name); definition != nil && !inline && !booleanFlag(definition) {
			i++
		}
	}
	return args, -1
}

// Consume values using registered arity, not their spelling: --title --output
// sets a title, and -- ends option processing even for flag-looking targets.
func watchWithoutFlags(args []string, definitions *flag.FlagSet, names ...string) []string {
	child := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			child = append(child, args[i:]...)
			break
		}
		name, _, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		definition := definitions.Lookup(name)
		isFlag := strings.HasPrefix(arg, "-") && arg != "-" && definition != nil
		remove := isFlag && has(names, name)
		if !remove {
			child = append(child, arg)
		}
		if isFlag && !inline {
			boolean, ok := definition.Value.(interface{ IsBoolFlag() bool })
			if !ok || !boolean.IsBoolFlag() {
				i++
				if !remove {
					child = append(child, args[i])
				}
			}
		}
	}
	return child
}

func validateWatchOptions(diagram string, o watchParsedOptions) error {
	if o.interval <= 0 {
		return errors.New("--interval must be greater than zero")
	}
	if o.debounce < 0 {
		return errors.New("--debounce must be zero or greater")
	}
	// Relation kinds are checked here too, so a typo fails before any
	// configuration or filesystem access.
	if diagram == "package" {
		if err := validatePackageRequest(o.pkg, o.fs.NArg(), ""); err != nil {
			return err
		}
		if o.pkg.set["relations"] {
			_, err := parseRelationKinds(o.pkg.relationKinds)
			return err
		}
		return nil
	}
	if _, err := validateClassRequest(o.class, o.fs.NArg(), false); err != nil {
		return err
	}
	if o.class.relationKinds != "" {
		_, err := parseRelationKinds(o.class.relationKinds)
		return err
	}
	return nil
}

func resolveWatchPlan(req watchRequest) (watchPlan, error) {
	plan, err := resolveWatchPlanInputs(req)
	if err == nil {
		return plan, nil
	}
	var attempt *watchAttemptError
	if errors.As(err, &attempt) {
		return watchPlan{}, err
	}
	return watchPlan{}, &watchAttemptError{code: exitArgs, err: err}
}

func resolveWatchPlanInputs(req watchRequest) (watchPlan, error) {
	o, _, err := parseWatchOptions(req.diagram, req.args, req.common)
	if err != nil {
		return watchPlan{}, err
	}
	if err := validateWatchOptions(req.diagram, o); err != nil {
		return watchPlan{}, err
	}
	common := o.common()
	configPath := common.configPath
	if configPath == "" {
		configPath = config.DefaultFile
	}
	configPath, err = filepath.Abs(configPath)
	if err != nil {
		return watchPlan{}, err
	}
	configSnapshot := make(watch.Snapshot)
	if err := watchSnapshotConfig(configSnapshot, configPath, common.configPath != ""); err != nil {
		return watchPlan{}, err
	}
	// Resolve with the child's loader so the plan and each generation agree
	// on precedence, validation and error text.
	var cfg config.Config
	var render renderer.Config
	var title string
	if req.diagram == "package" {
		s, err := loadPackageConfiguration(o.pkg, o.fs.NArg() > 0, "")
		if err != nil {
			return watchPlan{}, err
		}
		cfg, render, title = s.cfg, s.render, s.plant.Title
	} else {
		s, err := loadClassConfiguration(o.class, o.fs.NArg() > 0, false)
		if err != nil {
			return watchPlan{}, err
		}
		cfg, render, title = s.cfg, s.render, s.opts.Title
	}
	configured := cfg.Language
	// Execution-ready arguments omit original output flags so the runner can
	// prepend its staged --output safely, including before a user's -- delimiter.
	plan := watchPlan{diagram: req.diagram, args: watchWithoutFlags(req.args, o.fs, "output", "o"), common: common,
		output: diagramOutputPath(cfg.Output.File), format: cfg.Output.Format, implicit: implicitOutput(cfg), title: title, renderer: render, snapshot: make(watch.Snapshot)}
	plan.explain = o.fs.Lookup("explain").Value.String() == "true"
	outputs := []string{plan.output}
	if plan.format != "plantuml" {
		outputs = append(outputs, strings.TrimSuffix(plan.output, filepath.Ext(plan.output))+"."+plan.format)
	}
	// Resolve outputs once per plan; collision checks then inspect each input
	// only, instead of resolving and stat-ing both names per input and output.
	outputInfos := make([]os.FileInfo, len(outputs))
	for i := range outputs {
		if (configured == "" || configured == "auto" || configured == langspec.CSharp.Name) && csharp.IsProjectMetadata(filepath.Base(outputs[i])) {
			return watchPlan{}, fmt.Errorf("watch output must not overwrite C# project metadata: %s", outputs[i])
		}
		for _, spec := range langspec.All() {
			if spec.ModuleFile != "" && filepath.Base(outputs[i]) == spec.ModuleFile {
				return watchPlan{}, fmt.Errorf("watch output must not overwrite %s module metadata: %s", spec.DisplayName, outputs[i])
			}
		}
		// Preserve link/.. until physical identity has been resolved.
		absolute, err := fsidentity.Absolute(outputs[i])
		if err != nil {
			return watchPlan{}, err
		}
		outputs[i] = absolute
		info, statErr := os.Lstat(outputs[i])
		if statErr != nil && !os.IsNotExist(statErr) {
			return watchPlan{}, statErr
		}
		if statErr == nil && !info.Mode().IsRegular() {
			return watchPlan{}, fmt.Errorf("watch output must be a regular file, not a symlink or directory: %s", outputs[i])
		}
		if statErr == nil {
			outputInfos[i] = info
		}
		physical, err := fsidentity.Resolve(outputs[i])
		if err != nil {
			return watchPlan{}, err
		}
		if i == 0 && physical != filepath.Clean(outputs[i]) {
			// Staging uses Dir(output), which cleans parent traversal. Publish
			// through the resolved path whenever that would change its meaning.
			plan.output = physical
		}
		outputs[i] = physical
	}
	if err := watchSnapshotConfig(plan.snapshot, configPath, common.configPath != ""); err != nil {
		return watchPlan{}, err
	}
	if plan.snapshot[configPath] != configSnapshot[configPath] {
		return watchPlan{}, errors.New("configuration changed while resolving watch inputs")
	}
	targets := diagramTargets(cfg.Source, o.fs.Args())
	var liveTargets []string
	directories := make(map[string]bool)
	var markerDirectories map[string]bool
	if configured == "" || configured == "auto" {
		markerDirectories = make(map[string]bool)
	}
	// Module files bind package identity (langspec.Spec.ModuleFile), so they are
	// observed for every language the configuration can select, together with
	// the project markers that also root packages (TypeScript's tsconfig.json).
	moduleFiles := make(map[string]bool)
	for _, spec := range langspec.All() {
		if spec.ModuleFile != "" && (configured == "" || configured == "auto" || configured == spec.Name) {
			moduleFiles[spec.ModuleFile] = true
			for _, marker := range spec.ProjectMarkers {
				moduleFiles[marker] = true
			}
		}
	}
	watchExcludes := cfg.Exclude
	var candidates []string
	for _, target := range targets {
		absolute, err := filepath.Abs(target)
		if err != nil {
			return watchPlan{}, err
		}
		if watchStagePath(absolute) {
			continue
		}
		// Walk and execute using the same absolute path spelling as generated
		// output and stage exclusions.
		target = absolute
		info, err := os.Stat(target)
		if err != nil {
			if !os.IsNotExist(err) {
				return watchPlan{}, &watchAttemptError{code: exitError, err: err}
			}
			plan.missing = true
			plan.snapshot[absolute] = [32]byte{}
			parent := filepath.Dir(absolute)
			watchAncestorDirectories(directories, parent, scanner.Boundary(parent, parent))
			continue
		}
		if !info.IsDir() {
			if langspec.ForExtension(target) == nil {
				return watchPlan{}, &watchAttemptError{code: exitError, err: fmt.Errorf("target is not a supported source file or directory: %s", target)}
			}
			parent := filepath.Dir(absolute)
			boundary := scanner.Boundary(parent, parent)
			watchAncestorDirectories(directories, parent, boundary)
			if markerDirectories != nil {
				watchAncestorDirectories(markerDirectories, parent, boundary)
			}
		} else {
			boundary := scanner.Boundary(absolute, absolute)
			watchAncestorDirectories(directories, absolute, boundary)
			if markerDirectories != nil {
				watchAncestorDirectories(markerDirectories, absolute, boundary)
			}
			for _, output := range outputs {
				collides, err := watchOutputInSourceScope(output, absolute, configured, cfg.Exclude)
				if err != nil {
					return watchPlan{}, err
				}
				if collides {
					return watchPlan{}, fmt.Errorf("watch output %s collides with selected source scope %s", output, target)
				}
			}
		}
		liveTargets = append(liveTargets, target)
		scope := scanner.NewScope(target, cfg.Exclude)
		err = scanner.WalkDir(target, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			relative, err := filepath.Rel(target, path)
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if strings.HasPrefix(entry.Name(), ".umlgen-watch-") || relative != "." && scope.ExcludedDirectory(relative) {
					if strings.HasPrefix(entry.Name(), ".umlgen-watch-") {
						absolute, err := filepath.Abs(path)
						if err != nil {
							return err
						}
						watchExcludes = append(watchExcludes, absolute)
					}
					return filepath.SkipDir
				}
				return nil
			}
			if relative != "." && scope.ExcludedPath(relative) {
				return nil
			}
			if moduleFiles[entry.Name()] {
				absolute, err := filepath.Abs(path)
				if err != nil {
					return err
				}
				if err := watchSnapshotMetadata(plan.snapshot, absolute, false, true); err != nil {
					return err
				}
			}
			if langspec.ForSource(path) != nil {
				absolute, err := filepath.Abs(path)
				if err != nil {
					return err
				}
				candidates = append(candidates, absolute)
			}
			return nil
		})
		if err != nil {
			return watchPlan{}, &watchAttemptError{code: exitError, err: err}
		}
	}
	plan.targets = liveTargets
	watchExcludes = append(watchExcludes, outputs...)
	plan.excludes = watchExcludes
	var selected []string
	checked := make(map[string]bool, len(candidates))
	if configured != "" && configured != "auto" || len(candidates) > 0 {
		backend, err := language.Select(cfg.Language, liveTargets, watchExcludes, nil)
		if err != nil {
			return watchPlan{}, err
		}
		// Inspect original candidates too: an existing source must never be
		// reclassified as disposable generated content by the output exclusion.
		for _, file := range candidates {
			if backend.MatchesPath(file) {
				output, err := watchOutputCollision(file, outputs, outputInfos)
				if err != nil {
					return watchPlan{}, err
				}
				if output != "" {
					return watchPlan{}, fmt.Errorf("watch output %s collides with source input %s", output, file)
				}
				checked[file] = true
			}
		}
		selected, err = scanSourceFiles(liveTargets, watchExcludes, backend)
		if err != nil {
			return watchPlan{}, &watchAttemptError{code: exitError, err: err}
		}
	}
	var projectRoots []string
	if len(selected) > 0 {
		var err error
		if projectRoots, err = packageSourceRoots(liveTargets); err != nil {
			return watchPlan{}, err
		}
	}
	var projectBoundaries map[string]bool
	for _, file := range selected {
		if watchStagePath(file) {
			continue
		}
		info, err := os.Lstat(file)
		if err := watchSnapshotInput(plan.snapshot, file, false, info, err); err != nil {
			return watchPlan{}, &watchAttemptError{code: exitError, err: err}
		}
		// Binders search module metadata no higher than this boundary.
		parent := filepath.Dir(file)
		watchAncestorDirectories(directories, parent, scanner.Boundary(parent, packageSourceContext(file, projectRoots)))
		if langspec.CSharp.MatchesPath(file) {
			if projectBoundaries == nil {
				projectBoundaries = make(map[string]bool)
			}
			root := csharp.ProjectBoundary(file, packageSourceContext(file, projectRoots))
			if !projectBoundaries[root] {
				projectBoundaries[root] = true
				for _, path := range csharp.ProjectMetadataPaths(root) {
					if _, seen := plan.snapshot[path]; !seen {
						if err := watchSnapshotMetadata(plan.snapshot, path, true, true); err != nil {
							return watchPlan{}, err
						}
					}
				}
			}
		}
	}
	plan.empty = true
	for _, file := range selected {
		if !watchStagePath(file) {
			plan.empty = false
			break
		}
	}
	// Absent ancestor metadata matters too: adding a module can change source
	// package/cache identity without changing any source bytes.
	for directory := range directories {
		for name := range moduleFiles {
			if err := watchSnapshotMetadata(plan.snapshot, filepath.Join(directory, name), true, true); err != nil {
				return watchPlan{}, err
			}
		}
	}
	if configured == "" || configured == "auto" {
		// Auto detection consults markers only at requested roots/ancestors,
		// unlike module package binding, which also consults source ancestors.
		for directory := range markerDirectories {
			for _, spec := range langspec.All() {
				for _, name := range spec.ProjectMarkers {
					// Module files are already observed in every ancestor.
					if moduleFiles[name] {
						continue
					}
					if langspec.IsMarkerPattern(name) {
						// The key names a pattern, not a file: never stat it.
						checked[watchSnapshotMarkerPattern(plan.snapshot, directory, name)] = true
						continue
					}
					// Detection uses only the marker's presence.
					if err := watchSnapshotMetadata(plan.snapshot, filepath.Join(directory, name), true, false); err != nil {
						return watchPlan{}, err
					}
				}
			}
		}
	}
	for input := range plan.snapshot {
		if checked[input] {
			continue
		}
		output, err := watchOutputCollision(input, outputs, outputInfos)
		if err != nil {
			return watchPlan{}, err
		}
		if output != "" {
			return watchPlan{}, fmt.Errorf("watch output %s collides with input %s", output, input)
		}
	}
	return plan, nil
}

// watchAncestorDirectories adds directory and its ancestors up to boundary
// (see scanner.Boundary), where the analysis's own metadata search stops.
func watchAncestorDirectories(directories map[string]bool, directory, boundary string) {
	for {
		directories[directory] = true
		parent := filepath.Dir(directory)
		if directory == boundary || parent == directory {
			return
		}
		directory = parent
	}
}

func watchSnapshotConfig(snapshot watch.Snapshot, path string, explicit bool) error {
	if explicit {
		return watchSnapshotFile(snapshot, path, true)
	}
	data, _, err := config.ReadImplicit(path)
	if err != nil {
		return fmt.Errorf("cannot read configuration %s: %w", path, err)
	}
	if data == nil {
		snapshot[path] = [32]byte{}
	} else {
		snapshot[path] = sha256.Sum256(data)
	}
	return nil
}

func watchSnapshotFile(snapshot watch.Snapshot, path string, optional bool) error {
	info, err := os.Stat(path)
	return watchSnapshotInput(snapshot, path, optional, info, err)
}

// presentMetadata and linkedMetadata fingerprint metadata whose content the
// analysis never reads: a marker used only for its presence, and a link or
// other non-regular entry, which the analysis treats as absent and never
// follows. Only a change of kind then changes the snapshot.
var (
	presentMetadata = sha256.Sum256([]byte("umlgen watch: present metadata"))
	linkedMetadata  = sha256.Sum256([]byte("umlgen watch: non-regular metadata"))
)

// watchSnapshotMetadata observes project metadata the way the analysis reads
// it: without following a link at path, and by content only when content is
// set.
func watchSnapshotMetadata(snapshot watch.Snapshot, path string, optional, content bool) error {
	info, err := os.Lstat(path)
	switch {
	case err == nil && !info.Mode().IsRegular():
		snapshot[path] = linkedMetadata
		return nil
	case err == nil && !content:
		snapshot[path] = presentMetadata
		return nil
	}
	return watchSnapshotInput(snapshot, path, optional, info, err)
}

func watchSnapshotInput(snapshot watch.Snapshot, path string, optional bool, info os.FileInfo, err error) error {
	if err != nil {
		if optional && os.IsNotExist(err) {
			snapshot[path] = [32]byte{}
			return nil
		}
		return fmt.Errorf("cannot inspect watch input %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("watch input is not a regular file: %s", path)
	}
	if info.Size() > scanner.MaxSourceBytes {
		return fmt.Errorf("watch input %s exceeds the %d MiB limit", path, scanner.MaxSourceBytes>>20)
	}
	data, err := readWatchInput(path, info)
	if err != nil {
		if optional && os.IsNotExist(err) {
			snapshot[path] = [32]byte{}
			return nil
		}
		return fmt.Errorf("cannot read watch input %s: %w", path, err)
	}
	snapshot[path] = sha256.Sum256(data)
	return nil
}

func readWatchInput(path string, info os.FileInfo) ([]byte, error) {
	file, err := openWatchInput(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("input replaced while reading")
	}
	data := make([]byte, int(info.Size())+1)
	n, err := io.ReadFull(file, data)
	switch err {
	case io.EOF, io.ErrUnexpectedEOF:
		return data[:n], nil
	case nil:
		return nil, errors.New("input grew while reading")
	default:
		return nil, err
	}
}

// watchSnapshotMarkerPattern observes the names matching a pattern marker
// such as *.csproj by listing directory: detection depends on whether a match
// exists, so adding, removing or renaming one changes the snapshot. An
// unreadable directory has no match, as in language detection. It returns the
// snapshot key, which is not a file path and must never be opened (Windows
// rejects the pattern characters as a file name).
func watchSnapshotMarkerPattern(snapshot watch.Snapshot, directory, pattern string) string {
	entries, _ := os.ReadDir(directory)
	var names []string
	for _, entry := range entries {
		if matched, _ := filepath.Match(pattern, entry.Name()); matched && entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	key := filepath.Join(directory, pattern)
	if len(names) == 0 {
		snapshot[key] = [32]byte{}
	} else {
		snapshot[key] = sha256.Sum256([]byte(strings.Join(names, "\x00")))
	}
	return key
}

func watchStagePath(path string) bool {
	slash := filepath.ToSlash(path)
	return strings.HasPrefix(slash, ".umlgen-watch-") || strings.Contains(slash, "/.umlgen-watch-")
}

// watchOutputCollision returns the output that input names, or "". Outputs are
// physical paths with their Lstat results from planning (nil while absent).
// Polling therefore costs one Lstat per input; only links, whose physical name
// may differ, and case-only name matches need watchSameFile's full resolution.
func watchOutputCollision(input string, outputs []string, infos []os.FileInfo) (string, error) {
	info, statErr := os.Lstat(input)
	if statErr != nil && !os.IsNotExist(statErr) {
		return "", statErr
	}
	exists := statErr == nil
	for i, output := range outputs {
		var collides bool
		var err error
		switch {
		case exists && info.Mode()&os.ModeSymlink != 0:
			collides, err = watchSameFile(input, output)
		case exists && infos[i] != nil:
			collides = os.SameFile(info, infos[i])
		case strings.EqualFold(filepath.Base(input), filepath.Base(output)):
			// An absent name has no inode; keep the case-only collision check.
			collides, err = watchSameFile(input, output)
		}
		if err != nil {
			return "", err
		}
		if collides {
			return output, nil
		}
	}
	return "", nil
}

func watchSameFile(a, b string) (bool, error) {
	leftPath, err := fsidentity.Resolve(a)
	if err != nil {
		return false, err
	}
	rightPath, err := fsidentity.Resolve(b)
	if err != nil {
		return false, err
	}
	if leftPath == rightPath {
		return true, nil
	}
	left, leftErr := os.Stat(a)
	right, rightErr := os.Stat(b)
	if leftErr != nil && !os.IsNotExist(leftErr) {
		return false, leftErr
	}
	if rightErr != nil && !os.IsNotExist(rightErr) {
		return false, rightErr
	}
	if leftErr == nil && rightErr == nil {
		return os.SameFile(left, right), nil
	}
	// An absent name has no inode to compare. Refuse case-only collisions
	// within the same physical parent, even on a case-sensitive filesystem.
	// This is output safety, not case-folding source or package identities.
	if !strings.EqualFold(filepath.Base(leftPath), filepath.Base(rightPath)) {
		return false, nil
	}
	leftParent, rightParent := filepath.Dir(leftPath), filepath.Dir(rightPath)
	if leftParent == rightParent {
		return true, nil
	}
	left, leftErr = os.Stat(leftParent)
	right, rightErr = os.Stat(rightParent)
	return leftErr == nil && rightErr == nil && os.SameFile(left, right), nil
}

func watchOutputInSourceScope(output, root, configured string, excludes []string) (bool, error) {
	spec := langspec.ForSource(output)
	if spec == nil || configured != "" && configured != "auto" && configured != spec.Name {
		return false, nil
	}
	physicalOutput, err := fsidentity.Resolve(output)
	if err != nil {
		return false, err
	}
	physicalRoot, err := fsidentity.Resolve(root)
	if err != nil {
		return false, err
	}
	rootInfo, err := os.Stat(physicalRoot)
	if err != nil {
		return false, err
	}
	// Compare ancestors physically too: EvalSymlinks does not canonicalize
	// path casing on case-insensitive filesystems.
	relative := filepath.Base(physicalOutput)
	for directory := filepath.Dir(physicalOutput); ; directory = filepath.Dir(directory) {
		info, statErr := os.Stat(directory)
		if statErr != nil && !os.IsNotExist(statErr) {
			return false, statErr
		}
		if directory == physicalRoot || statErr == nil && os.SameFile(rootInfo, info) {
			break
		}
		if directory == filepath.Dir(directory) {
			return false, nil
		}
		relative = filepath.Join(filepath.Base(directory), relative)
	}
	// Apply exclusions using the spelling seen by the source scanner, not
	// an output alias or a symlink's physical destination.
	scopedOutput := filepath.Join(root, relative)
	scope := scanner.NewScope(root, excludes)
	if scope.ExcludedPath(relative) || watchStagePath(scopedOutput) {
		return false, nil
	}
	for directory := filepath.Dir(relative); directory != "."; directory = filepath.Dir(directory) {
		if scope.ExcludedDirectory(directory) {
			return false, nil
		}
	}
	return true, nil
}
