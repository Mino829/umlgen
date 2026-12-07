#!/usr/bin/env python3
"""Check that README.md and README.en.md stay consistent with the CLI and each other.

- Every --long-flag in a umlgen command inside a fenced code block of either
  README or of docs/usage.md (the detailed reference the Japanese README
  links to) must appear in the help of the command it is passed to.
- The exit codes listed in both READMEs' exit-code tables must match.
- Relative links in README.en.md must point to existing files.
"""

import argparse
from pathlib import Path
import re
import shlex
import subprocess
import sys

READMES = ("README.md", "README.en.md")
FLAG_DOCS = READMES + ("docs/usage.md",)
# diff and watch accept the class and package flags, as their help states.
INHERITED = {"diff": ("class", "package"), "watch": ("class", "package")}
# Known README.md drift: (README, command, flag). Keep empty unless a mismatch
# cannot be fixed in the README right away; explain each entry.
ALLOWED = set()

FENCE = re.compile(r"^\s*(```+|~~~+)")
HELP_FLAG = re.compile(r"--([a-z][a-z0-9-]*)")
LONG_FLAG = re.compile(r"^--([a-z][a-z0-9-]*)(?:=.*)?$")
COMMAND_ROW = re.compile(r"^  ([a-z]+)\s{2,}\S")
EXIT_HEADING = re.compile(r"^##\s+(Exit codes|終了コード)\s*$")
LINK = re.compile(r"\]\(\s*<?([^)\s>]+)>?(?:\s+\"[^\"]*\")?\s*\)")


def run_help(binary, *args):
    result = subprocess.run([str(binary), *args, "--help"], capture_output=True, text=True, check=False)
    if result.returncode != 0:
        raise SystemExit(f"umlgen {' '.join(args)} --help exited {result.returncode}:\n{result.stderr}")
    return result.stdout + result.stderr


def command_flags(binary):
    root = run_help(binary)
    commands = [m.group(1) for line in root.splitlines()
                if (m := COMMAND_ROW.match(line)) and m.group(1) != "help"]
    if not commands:
        raise SystemExit("could not read the command list from umlgen --help")
    global_flags = set(HELP_FLAG.findall(root))
    own = {name: set(HELP_FLAG.findall(run_help(binary, name))) for name in commands}
    flags = {}
    for name in commands:
        flags[name] = own[name] | global_flags
        for parent in INHERITED.get(name, ()):
            flags[name] |= own[parent]
    return flags


def code_blocks(text):
    """Yield (line number, logical line) for fenced code, joining continuations."""
    fence = None
    pending, start = "", 0
    for number, line in enumerate(text.splitlines(), 1):
        match = FENCE.match(line)
        if fence is None:
            if match:
                fence = match.group(1)
            continue
        if match and match.group(1).startswith(fence) and not line.strip()[len(match.group(1)):]:
            fence = None
            continue
        stripped = line.rstrip()
        if not pending:
            start = number
        if stripped.endswith(("\\", "`")) and not stripped.endswith("```"):
            pending += stripped[:-1] + " "
            continue
        yield start, pending + stripped
        pending = ""


def invocations(line):
    """Return the umlgen arguments of a shell line, or None if it does not run umlgen."""
    try:
        tokens = shlex.split(line, comments=True)
    except ValueError:
        tokens = line.split()
    while tokens and re.match(r"^[A-Za-z_][A-Za-z0-9_]*=", tokens[0]):
        tokens = tokens[1:]
    if tokens[:1] in (["umlgen"], ["./umlgen"]):
        return tokens[1:]
    if tokens[:3] == ["go", "run", "./cmd/umlgen"]:
        return tokens[3:]
    return None


def check_flags(root, flags):
    any_flags = set().union(*flags.values())
    problems = []
    for readme in FLAG_DOCS:
        for number, line in code_blocks((root / readme).read_text(encoding="utf-8")):
            args = invocations(line)
            if args is None:
                continue
            words = args[:args.index("--")] if "--" in args else args
            command = next((word for word in words if word in flags), None)
            allowed = flags[command] if command else any_flags
            for word in words:
                match = LONG_FLAG.match(word)
                if not match or match.group(1) in allowed:
                    continue
                if (readme, command, match.group(1)) in ALLOWED:
                    continue
                problems.append(f"{readme}:{number}: --{match.group(1)} is not in "
                                f"'umlgen {command or '<any command>'} --help'")
    return problems


def exit_codes(path):
    lines = path.read_text(encoding="utf-8").splitlines()
    start = next((n for n, line in enumerate(lines) if EXIT_HEADING.match(line)), None)
    if start is None:
        raise SystemExit(f"{path.name}: no exit-code section")
    codes = []
    for line in lines[start + 1:]:
        if line.startswith("#"):
            break
        cell = line.strip().strip("|").split("|")[0].strip() if line.lstrip().startswith("|") else ""
        if cell.isdigit():
            codes.append(int(cell))
        elif codes and not line.lstrip().startswith("|"):
            break
    if not codes:
        raise SystemExit(f"{path.name}: the exit-code section has no table")
    return codes


def check_links(root, readme):
    problems = []
    for number, line in enumerate((root / readme).read_text(encoding="utf-8").splitlines(), 1):
        for target in LINK.findall(line):
            if re.match(r"^[a-z][a-z0-9+.-]*:", target, re.IGNORECASE) or target.startswith("#"):
                continue
            path = target.split("#", 1)[0].split("?", 1)[0]
            if not (root / readme).parent.joinpath(path).exists():
                problems.append(f"{readme}:{number}: relative link target does not exist: {target}")
    return problems


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--binary", type=Path, required=True, help="built umlgen executable")
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parent.parent,
                        help="directory containing the READMEs (default: repository root)")
    args = parser.parse_args()
    root = args.root.resolve()

    problems = check_flags(root, command_flags(args.binary.resolve()))
    japanese, english = exit_codes(root / "README.md"), exit_codes(root / "README.en.md")
    if japanese != english:
        problems.append(f"exit codes differ: README.md {japanese}, README.en.md {english}")
    problems += check_links(root, "README.en.md")

    if problems:
        print("\n".join(problems), file=sys.stderr)
        return 1
    print(f"README sync OK: flags in {', '.join(FLAG_DOCS)}; exit codes {english}; README.en.md links")
    return 0


if __name__ == "__main__":
    sys.exit(main())
