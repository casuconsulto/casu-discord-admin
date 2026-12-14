#!/usr/bin/env python3
"""sync misc/project-pages forum posts from the hub registry.

oz, dec 14 2026: misc section, one forum post per project directly
experienceable by the end user and accessible from the hub — not
github repos. excluded by oz: cad-pems-tracker, markus-mirror,
journal-viewer, muse-dash, socials. entries with no user-facing
link are skipped (nothing to experience yet).

idempotent: posts matched by exact title; existing posts are left
alone (drift reported, never edited/deleted). re-run any time the
registry grows:

    python3 tools/sync_project_pages.py [--dry-run]

writes go through the casu-mcp discord helper (admin bot, audited).
seed posts carry no signature tag: the tacitus account speaks in
its own voice (oz, dec 14 2026).
"""
import argparse
import json
import subprocess
import time
import sys
import tempfile
import urllib.request
from pathlib import Path

GUILD_ID = "1581939894119301251"
REGISTRY_URL = "https://api.casuconsulto.click/registry/projects.json"
HELPER = Path.home() / "workspace/custom-connectors/custom.casu-mcp/bin/discord.py"
EXCLUDED = {"cad-pems-tracker", "markus-mirror", "journal-viewer",
            "muse-dash", "socials"}
# big projects with their own channels: post links over to them
CHANNEL_LINKS = {
    "gigglebitch": ("1581947891751329852", "the gigglebitch section"),
    "kinesys": ("1581947242766536814", "#kinesys in the lab"),
    "trackist": ("1581947243357806724", "#trackist in the lab"),
    "laplaya": ("1581947244435873805", "#la-playa in the lab"),
    "wordspace": ("1581947246591873034", "#wordspace in the lab"),
}


def call(tool, args):
    with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False) as f:
        json.dump(args, f)
        path = f.name
    out = subprocess.run([str(HELPER), "call-tool", "--name", tool,
                          "--arguments-file", path],
                         capture_output=True, text=True, timeout=120)
    if out.returncode != 0:
        raise SystemExit(f"{tool} failed: {out.stderr.strip()[:400]}")
    data = json.loads(out.stdout)
    sc = data.get("structuredContent") or {}
    if sc.get("ok") is False:
        raise SystemExit(f"{tool} error: {sc.get('error')}")
    return sc.get("data")


def fetch_projects():
    with urllib.request.urlopen(REGISTRY_URL, timeout=30) as r:
        d = json.load(r)
    items = d if isinstance(d, list) else d.get("projects", [])
    keep, dropped = [], []
    for p in items:
        if p["id"] in EXCLUDED:
            dropped.append((p["id"], "excluded by oz"))
        elif not p.get("visible"):
            dropped.append((p["id"], "not hub-visible"))
        elif not (p.get("link") or {}).get("url"):
            dropped.append((p["id"], "no user-facing link"))
        else:
            keep.append(p)
    return keep, dropped


def seed_content(p):
    lines = [p.get("summary") or p["title"], ""]
    details = p.get("details") or []
    if details:
        lines += [details[0], ""]
    lines.append(f"open it: {p['link']['url']}")
    if (p.get("repo") or {}).get("url"):
        lines.append(f"source: {p['repo']['url']}")
    if p.get("status"):
        lines.append(f"status: {p['status'].lower()}")
    if p["id"] in CHANNEL_LINKS:
        cid, label = CHANNEL_LINKS[p["id"]]
        lines.append(f"discussion also lives in {label}: <#{cid}>")
    text = "\n".join(lines)
    return text[:1990]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--dry-run", action="store_true")
    args = ap.parse_args()

    projects, dropped = fetch_projects()
    print(f"registry set: {len(projects)} projects")
    for pid, why in dropped:
        print(f"  dropped {pid}: {why}")

    channels = call("discord_channels_list", {"guild_id": GUILD_ID})
    forum = next((c for c in channels
                  if c["name"] == "project-pages" and c["type"] == 15), None)
    if forum is None:
        raise SystemExit("project-pages forum channel not found; "
                         "apply structure config first")
    print(f"forum: {forum['id']}")

    # forum tags from registry categories, preserving existing tag ids
    cats = sorted({c for p in projects for c in p.get("categories", [])})
    existing_tags = {t["name"]: t for t in forum.get("available_tags") or []}
    if set(existing_tags) != set(cats):
        tags = [{"id": existing_tags[c]["id"], "name": c} if c in existing_tags
                else {"name": c} for c in cats]
        if args.dry_run:
            print(f"would set forum tags: {cats}")
        else:
            forum = call("discord_channel_edit", {
                "channel_id": forum["id"], "available_tags": tags,
                "reason": "project-pages tags from registry categories"})
            print(f"forum tags set: {cats}")
    tag_ids = {t["name"]: t["id"] for t in forum.get("available_tags") or []}

    # existing posts: active + archived public threads in the forum
    posts = {}
    active = call("discord_threads_active_list", {"guild_id": GUILD_ID})
    for t in (active or {}).get("threads", []):
        if t.get("parent_id") == forum["id"]:
            posts[t["name"]] = t["id"]
    archived = call("discord_threads_archived_public_list",
                    {"channel_id": forum["id"], "limit": 100})
    for t in (archived or {}).get("threads", []):
        posts.setdefault(t["name"], t["id"])
    print(f"existing posts: {len(posts)}")

    created = []
    for p in projects:
        title = p["title"][:100]
        if title in posts:
            continue
        applied = [tag_ids[c] for c in p.get("categories", [])
                   if c in tag_ids][:5]
        if args.dry_run:
            print(f"would create post: {title} tags={p.get('categories')}")
            created.append(title)
            continue
        t = None
        for attempt in range(20):
            try:
                t = call("discord_thread_create", {
                    "channel_id": forum["id"], "name": title,
                    "message_content": seed_content(p),
                    "applied_tags": applied or None,
                    "auto_archive_duration": 10080,
                    "reason": "misc project-pages sync from hub registry (oz dec 14)"})
                break
            except SystemExit:
                # rate limit / timeout: post may still have landed.
                # re-check before retrying so we never duplicate.
                print(f"  retry {attempt + 1} for {title} after 90s",
                      flush=True)
                time.sleep(90)
                active = call("discord_threads_active_list",
                              {"guild_id": GUILD_ID})
                found = [x for x in (active or {}).get("threads", [])
                         if x.get("parent_id") == forum["id"]
                         and x["name"] == title]
                if found:
                    t = found[0]
                    break
        if t is None:
            raise SystemExit(f"giving up on {title}")
        created.append(title)
        print(f"created post: {title} -> {t['id']}", flush=True)
        time.sleep(15)  # forum post creation rate-limits hard

    wanted = {p["title"][:100] for p in projects}
    drift = sorted(set(posts) - wanted)
    print(f"created: {len(created)}; already present: "
          f"{len(wanted & set(posts))}; drift posts not in registry set: "
          f"{drift or 'none'}")


if __name__ == "__main__":
    main()
