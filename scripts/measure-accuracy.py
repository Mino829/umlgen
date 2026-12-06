#!/usr/bin/env python3
"""Measure umlgen's class and package analysis on pinned open-source projects.

Each project of scripts/accuracy-corpus.json is fetched at its pinned commit
(source files only, through a sparse partial clone) and analysed with
`umlgen class --explain` and `umlgen package --dependency-source both
--explain`, without the cache. The report counts files dropped by syntax
errors, crashes, the displayed types and relations, unresolved references
(class --explain and the package legend) and the most frequent unresolved
reference names, which are the starting point of triage (#293).

`--sample N` also writes N relations per language, chosen with a fixed seed,
with their declaration evidence for review against the source.
"""

import argparse
import json
from pathlib import Path
import random
import re
import subprocess
import sys
import time

SOURCES = {
    "java": ["*.java"],
    "go": ["*.go", "go.mod", "go.work"],
    "csharp": ["*.cs", "*.csproj", "*.props", "*.targets", "global.json"],
    "typescript": ["*.ts", "*.tsx", "package.json", "tsconfig*.json"],
    "kotlin": ["*.kt"],
    "python": ["*.py", "pyproject.toml", "setup.py", "setup.cfg"],
}

# Declarations of type names in source text, by language: an approximation
# that tells unresolved references naming a declaration of the project
# (likely umlgen misses) from references to libraries.
DECLARATIONS = {
    "java": [r"\b(?:class|interface|enum|record|@interface)\s+(\w+)"],
    "go": [r"(?m)^type\s+(\w+)"],
    "csharp": [r"\b(?:class|interface|enum|struct|record)\s+(\w+)", r"\bdelegate\s+[\w<>\[\],.? ]+?\s+(\w+)\s*[<(]"],
    "typescript": [r"\b(?:class|interface|enum|type|namespace)\s+(\w+)"],
    "kotlin": [r"\b(?:class|interface|object|typealias)\s+(\w+)"],
    "python": [r"(?m)^\s*class\s+(\w+)", r"(?m)^([A-Z]\w*)\s*(?::\s*[\w.\[\], ]+)?\s*=", r"(?m)^type\s+(\w+)"],
}
EXTENSIONS = {"java": (".java",), "go": (".go",), "csharp": (".cs",), "typescript": (".ts", ".tsx"), "kotlin": (".kt",), "python": (".py",)}


def declared_names(root, language):
    patterns = [re.compile(p) for p in DECLARATIONS[language]]
    names = set()
    for path in root.rglob("*"):
        if path.suffix in EXTENSIONS[language] and path.is_file():
            text = path.read_text(encoding="utf-8", errors="replace")
            for pattern in patterns:
                names.update(pattern.findall(text))
    return names


def project_name(reference, language, declared):
    """Whether reference names a type declared in the project. A Go reference
    qualified by a package (http.ResponseWriter) names another package."""
    if language == "go" and "." in reference:
        return False
    return re.split(r"[.:]", re.sub(r"[<\[].*$", "", reference))[-1] in declared


PARSE_WARNING = re.compile(r"^Warning: failed to parse (.+?): (.*)$")
TYPE_DECLARATION = re.compile(r'^\s*(?:abstract\s+)?(?:class|interface|enum|annotation|struct|entity|protocol|record)\s+"([^"]*)"\s+as\s+T_')
RELATION_LINE = re.compile(r"^\s*T_\S+\s+\S*(?:--|\.\.)\S*\s+(?:\"[^\"]*\"\s+)?T_\S+")
UNRESOLVED = re.compile(r'^  (\S+) \[([a-z ]+), unresolved\]: reference="((?:[^"\\]|\\.)*)"')
TYPE_ALIAS = re.compile(r'^  \S+ \[[a-z ]+, type-alias\]: reference=')
LEGEND = re.compile(r"Selected-scope diagnostics: unresolved=(\d+); ambiguous=(\d+); syntax failures=(\d+); read failures=(\d+); unsupported=(\d+)")
RELATION_HEADER = re.compile(r"^(\S+) -> (\S+) \[([a-z]+)(.*)\]$")
EVIDENCE = re.compile(r"^  (.+):(\d+): (.*)$")


def fetch(project, root):
    """Check the project's source files out at its pinned commit under root."""
    checkout = root / f"{project['name']}@{project['commit'][:12]}"
    head = subprocess.run(["git", "-C", str(checkout), "rev-parse", "HEAD"], capture_output=True, text=True)
    if head.returncode == 0 and head.stdout.strip() == project["commit"]:
        return checkout
    checkout.mkdir(parents=True, exist_ok=True)
    for command in (
        ["git", "init", "--quiet"],
        ["git", "remote", "add", "origin", project["repository"]],
        ["git", "sparse-checkout", "set", "--no-cone", *SOURCES[project["language"]]],
        ["git", "fetch", "--quiet", "--depth", "1", "--filter=blob:none", "origin", project["commit"]],
        ["git", "checkout", "--quiet", "FETCH_HEAD"],
    ):
        result = subprocess.run(command, cwd=checkout, capture_output=True, text=True)
        if result.returncode != 0 and command[1] != "remote":
            raise SystemExit(f"{project['name']}: {' '.join(command)} failed:\n{result.stderr}")
    return checkout


def run(binary, arguments, cwd):
    start = time.monotonic()
    result = subprocess.run([str(binary), *arguments], cwd=cwd, capture_output=True, text=True)
    return result, time.monotonic() - start


def measure(binary, project, checkout, out_dir):
    target = project["source"]
    language = project["language"]
    if not (checkout / target).exists():
        raise SystemExit(f"{project['name']}: source {target} does not exist at {project['commit']}")
    class_output = out_dir / f"{project['name']}-class.puml"
    package_output = out_dir / f"{project['name']}-package.puml"
    class_output.unlink(missing_ok=True)
    package_output.unlink(missing_ok=True)
    class_run, class_seconds = run(binary, ["class", target, "--language", language, "--explain", "--no-cache", "-o", str(class_output)], checkout)
    package_run, package_seconds = run(binary, ["package", target, "--language", language, "--dependency-source", "both", "--explain", "--no-cache", "-o", str(package_output)], checkout)
    (out_dir / f"{project['name']}-class.explain.txt").write_text(class_run.stdout, encoding="utf-8")

    failures = {}
    for line in class_run.stderr.splitlines():
        if match := PARSE_WARNING.match(line):
            failures[str(Path(match.group(1)).resolve().relative_to(checkout.resolve()))] = match.group(2)
    diagram = class_output.read_text(encoding="utf-8") if class_output.exists() else ""
    types = [m.group(1) for line in diagram.splitlines() if (m := TYPE_DECLARATION.match(line))]
    relations = sum(1 for line in diagram.splitlines() if RELATION_LINE.match(line))
    declared = declared_names(checkout / target, language)
    unresolved = {}
    aliases = 0
    for line in class_run.stdout.splitlines():
        if match := UNRESOLVED.match(line):
            unresolved[match.group(3)] = unresolved.get(match.group(3), 0) + 1
        elif TYPE_ALIAS.match(line):
            aliases += 1
    legend = None
    if package_output.exists() and (match := LEGEND.search(package_output.read_text(encoding="utf-8"))):
        legend = dict(zip(["unresolved", "ambiguous", "syntax_failures", "read_failures", "unsupported"], map(int, match.groups())))
    return {
        "name": project["name"],
        "language": language,
        "commit": project["commit"],
        "source": target,
        "class_exit": class_run.returncode,
        "package_exit": package_run.returncode,
        "class_seconds": round(class_seconds, 2),
        "package_seconds": round(package_seconds, 2),
        "parse_failures": failures,
        "types": len(types),
        "relations": relations,
        "unresolved_references": sum(unresolved.values()),
        "type_alias_references": aliases,
        "project_name_misses": sum(count for name, count in unresolved.items() if project_name(name, language, declared)),
        "top_unresolved": sorted(unresolved.items(), key=lambda item: (-item[1], item[0]))[:15],
        "top_project_name_misses": sorted(((n, c) for n, c in unresolved.items() if project_name(n, language, declared)), key=lambda item: (-item[1], item[0]))[:15],
        "package": legend,
        "errors": [line for line in (class_run.stderr + package_run.stderr).splitlines() if line.startswith("Error")],
    }


def relations_of(explanation):
    """Yield (relation header, first evidence line) from class --explain output."""
    lines = explanation.splitlines()
    for index, line in enumerate(lines):
        if (match := RELATION_HEADER.match(line)) and index + 1 < len(lines):
            if evidence := EVIDENCE.match(lines[index + 1]):
                yield match, evidence


def sample(results, out_dir, count, seed):
    by_language = {}
    for result in results:
        explanation = (out_dir / f"{result['name']}-class.explain.txt").read_text(encoding="utf-8")
        for relation, evidence in relations_of(explanation):
            by_language.setdefault(result["language"], []).append((result["name"], relation, evidence))
    rng = random.Random(seed)
    lines = [f"# Relation sample (seed {seed}, {count} per language)", ""]
    for language in sorted(by_language):
        chosen = rng.sample(by_language[language], min(count, len(by_language[language])))
        lines += [f"## {language}", "", "| # | Project | Relation | Evidence | Correct |", "| --- | --- | --- | --- | --- |"]
        for number, (name, relation, evidence) in enumerate(chosen, 1):
            text = f"`{relation.group(1)}` -> `{relation.group(2)}` [{relation.group(3)}{relation.group(4)}]".replace("|", "\\|")
            where = f"`{Path(evidence.group(1)).name}:{evidence.group(2)}` {evidence.group(3)}".replace("|", "\\|")
            lines.append(f"| {number} | {name} | {text} | {where} | |")
        lines.append("")
    (out_dir / "relation-sample.md").write_text("\n".join(lines), encoding="utf-8")


def markdown(results):
    lines = [
        "| Project | Language | Types | Relations | Files dropped | Unresolved (class) | Naming project declarations | Type aliases | Package unresolved | Package ambiguous | class s | package s |",
        "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |",
    ]
    for r in results:
        package = r["package"] or {}
        lines.append(f"| {r['name']} | {r['language']} | {r['types']} | {r['relations']} | {len(r['parse_failures'])} | {r['unresolved_references']} | {r['project_name_misses']} | {r['type_alias_references']} | {package.get('unresolved', '-')} | {package.get('ambiguous', '-')} | {r['class_seconds']} | {r['package_seconds']} |")
    return "\n".join(lines) + "\n"


COUNT_LABELS = {
    "files_dropped": "Files dropped",
    "project_name_misses": "Naming project declarations",
    "package_ambiguous": "Package ambiguous",
}


def crashed(result):
    return result["class_exit"] not in (0, 3) or result["package_exit"] not in (0, 3)


def baseline_metrics(result):
    return {
        "crashed": crashed(result),
        "files_dropped": len(result["parse_failures"]),
        "project_name_misses": result["project_name_misses"],
        "package_ambiguous": None if result["package"] is None else result["package"]["ambiguous"],
        "relations": result["relations"],
    }


def load_baseline(path, project_names):
    try:
        baseline = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as error:
        raise SystemExit(f"{path}: {error}") from None
    if not isinstance(baseline, dict):
        raise SystemExit(f"{path}: expected an object keyed by project name")
    errors = []
    if missing := project_names - baseline.keys():
        errors.append(f"Missing from baseline: {', '.join(sorted(missing))}")
    if extra := baseline.keys() - project_names:
        errors.append(f"Missing from corpus: {', '.join(sorted(extra))}")
    if errors:
        raise SystemExit("\n".join(errors))
    for name, metrics in baseline.items():
        if not isinstance(metrics, dict) or type(metrics.get("crashed")) is not bool:
            raise SystemExit(f"{path}: {name}: crashed must be a boolean")
        for field in (*COUNT_LABELS, "relations"):
            value = metrics.get(field)
            if type(value) is not int or value < 0:
                raise SystemExit(f"{path}: {name}: {field} must be a non-negative integer")
    return baseline


def baseline_regressions(baseline, measured):
    rows = []
    for name, actual in measured.items():
        expected = baseline[name]
        if actual["crashed"]:
            rows.append((name, "Abnormal exit", expected["crashed"], True))
        for field, label in COUNT_LABELS.items():
            if actual[field] is None or actual[field] > expected[field]:
                rows.append((name, label, expected[field], "unavailable" if actual[field] is None else actual[field]))
        if 100 * actual["relations"] < 95 * expected["relations"]:
            rows.append((name, "Relations", expected["relations"], actual["relations"]))
    return rows


def baseline_markdown(regressions):
    heading = "\n## Baseline comparison\n\n"
    if not regressions:
        return heading + "No regressions.\n"
    lines = ["| Project | Metric | Baseline | Measured |", "| --- | --- | --- | --- |"]
    lines.extend(f"| {name} | {metric} | {expected} | {actual} |" for name, metric, expected, actual in regressions)
    return heading + "\n".join(lines) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--binary", type=Path, required=True)
    parser.add_argument("--corpus", type=Path, default=Path(__file__).with_name("accuracy-corpus.json"))
    parser.add_argument("--baseline", type=Path, default=Path(__file__).with_name("accuracy-baseline.json"))
    baseline_mode = parser.add_mutually_exclusive_group()
    baseline_mode.add_argument("--check-baseline", action="store_true", help="fail on regressions against the baseline")
    baseline_mode.add_argument("--update-baseline", action="store_true", help="replace baseline metrics for measured projects")
    parser.add_argument("--work-dir", type=Path, required=True, help="checkouts and outputs (reused across runs)")
    parser.add_argument("--project", action="append", help="measure only these projects (repeatable)")
    parser.add_argument("--sample", type=int, default=0, help="relations per language to sample for review")
    parser.add_argument("--seed", type=int, default=293)
    args = parser.parse_args()
    projects = json.loads(args.corpus.read_text(encoding="utf-8"))["projects"]
    project_names = {p["name"] for p in projects}
    if args.project:
        selected = set(args.project)
        if unknown := selected - project_names:
            raise SystemExit(f"Missing from corpus: {', '.join(sorted(unknown))}")
        projects = [p for p in projects if p["name"] in selected]
    if args.check_baseline or args.update_baseline:
        baseline = load_baseline(args.baseline, project_names)
    work = args.work_dir.resolve()
    out_dir = work / "results"
    out_dir.mkdir(parents=True, exist_ok=True)
    results = []
    for project in projects:
        print(f"measuring {project['name']} ({project['language']})", file=sys.stderr)
        results.append(measure(args.binary.resolve(), project, fetch(project, work / "checkouts"), out_dir))
    report = markdown(results)
    if args.check_baseline or args.update_baseline:
        measured = {r["name"]: baseline_metrics(r) for r in results}
    if args.check_baseline:
        regressions = baseline_regressions(baseline, measured)
        report += baseline_markdown(regressions)
    (out_dir / "results.json").write_text(json.dumps(results, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    (out_dir / "summary.md").write_text(report, encoding="utf-8")
    if args.sample:
        sample(results, out_dir, args.sample, args.seed)
    print(report, end="")
    if args.check_baseline:
        if regressions:
            raise SystemExit(1)
        return
    failures = [r["name"] for r in results if crashed(r)]
    if failures:
        raise SystemExit(f"umlgen failed on: {', '.join(failures)}")
    if args.update_baseline:
        missing = [name for name, metrics in measured.items() if metrics["package_ambiguous"] is None]
        if missing:
            raise SystemExit(f"Package ambiguous unavailable for: {', '.join(missing)}")
        baseline.update(measured)
        args.baseline.write_text(json.dumps(baseline, indent=2, ensure_ascii=False, sort_keys=True) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
