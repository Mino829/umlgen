#!/usr/bin/env python3
"""Report GitHub repository usage with an authenticated gh CLI."""

import argparse
from datetime import datetime, timezone
import json
from pathlib import Path
import re
import subprocess
import tempfile


COUNTS_QUERY = """query($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) {
    stargazerCount
    forkCount
    watchers { totalCount }
    issues(states: OPEN) { totalCount }
  }
}"""
ACTIVITY = ("views", "clones")


def gh_api(endpoint, *args):
    result = subprocess.run(
        ["gh", "api", "--hostname", "github.com", endpoint, *args],
        capture_output=True, encoding="utf-8", check=False,
    )
    if result.returncode:
        raise RuntimeError(f"gh api {endpoint}: {result.stderr.strip()}")
    return json.loads(result.stdout)


def collect(repo):
    owner, name = repo.split("/")
    counts = gh_api("graphql", "-f", f"query={COUNTS_QUERY}",
                    "-f", f"owner={owner}", "-f", f"name={name}")["data"]["repository"]
    endpoint = f"repos/{repo}"
    releases = []
    for page in gh_api(f"{endpoint}/releases", "--paginate", "--slurp"):
        for release in page:
            assets = [{"id": asset["id"], "name": asset["name"], "downloads": asset["download_count"]}
                      for asset in release["assets"]]
            releases.append({"id": release["id"], "tag": release["tag_name"], "assets": assets,
                             "downloads": sum(asset["downloads"] for asset in assets)})
    traffic = {kind: gh_api(f"{endpoint}/traffic/{kind}?per=day") for kind in ACTIVITY}
    for kind in ("referrers", "paths"):
        traffic[kind] = gh_api(f"{endpoint}/traffic/popular/{kind}")
    return {
        "repo": repo,
        "collected_at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "counts": {"stars": counts["stargazerCount"], "forks": counts["forkCount"],
                   "watchers": counts["watchers"]["totalCount"],
                   "open_issues": counts["issues"]["totalCount"]},
        "downloads": {"total": sum(release["downloads"] for release in releases), "releases": releases},
        "traffic": traffic,
    }


def daily_traffic(traffic):
    days = {}
    for kind in ACTIVITY:
        for entry in traffic[kind][kind]:
            date = entry["timestamp"][:10]  # GitHub's daily buckets are UTC.
            days.setdefault(date, {})[kind] = {"count": entry["count"], "uniques": entry["uniques"]}
    return days


def write_atomic(path, chunks):
    # A failed write must not truncate the only copy of older traffic data.
    stream = tempfile.NamedTemporaryFile(dir=path.parent, delete=False, mode="w", encoding="utf-8")
    temp = Path(stream.name)
    try:
        with stream:
            stream.writelines(chunks)
        temp.replace(path)
    finally:
        temp.unlink(missing_ok=True)


def record(history, snapshot, days):
    history.mkdir(parents=True, exist_ok=True)
    latest = history / "latest.json"
    daily = history / "traffic.jsonl"
    previous = json.loads(latest.read_text(encoding="utf-8")) if latest.exists() else None
    saved = {}
    if daily.exists():
        with daily.open(encoding="utf-8") as stream:
            for line in stream:
                row = json.loads(line)
                saved[row.pop("date")] = row
    for date, metrics in days.items():
        # Refresh overlapping buckets (today's count can still change).
        # An absent metric does not erase an earlier observation.
        saved.setdefault(date, {}).update(metrics)
    write_atomic(daily, (json.dumps({"date": date, **saved[date]}) + "\n" for date in sorted(saved)))
    write_atomic(latest, (json.dumps(snapshot, ensure_ascii=False, indent=2) + "\n",))
    return previous


def delta(current, previous):
    return "—" if previous is None else f"{current - previous:+d}"


def md_text(value):
    return re.sub(r"([\\`*_\[\]<>|~])", r"\\\1", " ".join(value.splitlines()))


def markdown(snapshot, days, previous):
    lines = [f"# Repository stats: {md_text(snapshot['repo'])}", "", f"Collected: {snapshot['collected_at']}"]
    lines.append(f"Compared with: {previous['collected_at']}" if previous else "No previous snapshot.")

    def table(title, headers, rows):
        lines.extend(("", f"## {title}", "", "| " + " | ".join(headers) + " |",
                      "| " + " | ".join("---" for _ in headers) + " |"))
        lines.extend("| " + " | ".join(map(str, row)) + " |" for row in rows)

    old_counts = previous["counts"] if previous else {}
    table("Repository", ("Metric", "Count", "Change"), (
        (label, snapshot["counts"][key], delta(snapshot["counts"][key], old_counts.get(key)))
        for key, label in (("stars", "Stars"), ("forks", "Forks"), ("watchers", "Watchers"),
                           ("open_issues", "Open issues"))
    ))

    def download_rows():
        current = snapshot["downloads"]
        old = previous["downloads"] if previous else {"releases": []}
        yield "Total", "—", current["total"], delta(current["total"], old.get("total"))
        old_releases = {release["id"]: release for release in old["releases"]}
        for release in current["releases"]:
            old_release = old_releases.get(release["id"], {})
            tag = md_text(release["tag"])
            yield tag, "—", release["downloads"], delta(release["downloads"], old_release.get("downloads"))
            old_assets = {asset["id"]: asset["downloads"] for asset in old_release.get("assets", ())}
            for asset in release["assets"]:
                count = asset["downloads"]
                yield tag, md_text(asset["name"]), count, delta(count, old_assets.get(asset["id"]))

    table("Release downloads", ("Release", "Asset", "Downloads", "Change"), download_rows())

    traffic = snapshot["traffic"]
    old_traffic = previous["traffic"] if previous else {}
    table("Traffic (GitHub's rolling 14-day window)", ("Metric", "Count", "Change", "Unique", "Change"), (
        (kind.capitalize(), traffic[kind]["count"], delta(traffic[kind]["count"], old_traffic.get(kind, {}).get("count")),
         traffic[kind]["uniques"], delta(traffic[kind]["uniques"], old_traffic.get(kind, {}).get("uniques")))
        for kind in ACTIVITY
    ))
    table("Daily traffic (UTC)", ("Date", "Views", "Unique views", "Clones", "Unique clones"), (
        (date, *(days[date].get(kind, {}).get(key, "—") for kind in ACTIVITY for key in ("count", "uniques")))
        for date in sorted(days)
    ))
    for kind, field in (("referrers", "referrer"), ("paths", "path")):
        table(f"Popular {kind}", (field.capitalize(), "Views", "Unique visitors"), (
            (md_text(item[field]), item["count"], item["uniques"]) for item in traffic[kind]
        ))
    return "\n".join(lines)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", required=True, metavar="OWNER/REPO", help="repository on github.com")
    parser.add_argument("--history", type=Path, help="directory for local JSON snapshots and daily traffic history")
    parser.add_argument("--format", choices=("markdown", "json"), default="markdown", help="stdout format (default: markdown)")
    args = parser.parse_args()
    if not re.fullmatch(r"[a-zA-Z0-9-]+/[a-zA-Z0-9_.-]+", args.repo) or args.repo.split("/")[1] in (".", ".."):
        parser.error("--repo must be OWNER/REPO")
    try:
        snapshot = collect(args.repo)
        previous = None
        days = daily_traffic(snapshot["traffic"]) if args.history or args.format == "markdown" else None
        if args.history:
            previous = record(args.history.expanduser() / args.repo.lower(), snapshot, days)
    except (OSError, RuntimeError, ValueError) as exc:
        parser.exit(1, f"repo-stats: {exc}\n")
    print(json.dumps(snapshot, ensure_ascii=False, indent=2) if args.format == "json" else markdown(snapshot, days, previous))


if __name__ == "__main__":
    main()
