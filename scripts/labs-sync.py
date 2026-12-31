#!/usr/bin/env python3
import argparse
import os
import re
from pathlib import Path

import yaml

from pocketbase import api, authenticate, check_available, load_env
from labs_sync_exercises import (
    exercise_type_errors, extract_exercises, rewrite_content_with_placeholders, validate_exercise_assets,
)
from labs_sync_final_check import final_check_errors, final_check_fields

_SLUG_RE = re.compile(r'^[A-Za-z0-9]+$')

LABS_DIR: Path  # set in main() from args.path


def folder_id(folder_path: Path) -> str:
    rel = folder_path.relative_to(LABS_DIR)
    return "_".join(rel.parts)


def lab_id(lab_path: Path) -> str:
    rel = lab_path.relative_to(LABS_DIR)
    return "_".join(rel.with_suffix("").parts)


def collect_folders(directory) -> list[Path]:
    """Return all subdirectory paths under directory, sorted (parents before children)."""
    path = Path(directory)
    folders = sorted(
        p for p in path.rglob("*")
        if p.is_dir() and not any(part.startswith(".") for part in p.relative_to(path).parts)
    )
    return folders


def collect_labs(directory) -> list[Path]:
    """Return all lab YAML files (excludes index.yaml)."""
    path = Path(directory)
    return sorted(
        p for p in path.rglob("*.yaml")
        if p.name != "index.yaml"
        and not any(part.startswith(".") for part in p.relative_to(path).parts)
    )


def validate_folder(path: Path) -> bool:
    fid = folder_id(path)
    errors = []
    for seg in path.relative_to(LABS_DIR).parts:
        if not _SLUG_RE.match(seg):
            errors.append(f"invalid segment '{seg}': only A-Za-z0-9 allowed")
    status = "ok" if not errors else "FAIL"
    print(f"  {status:<4}  {fid}  (folder)")
    for e in errors:
        print(f"          {e}")
    return not errors


VM_PROTOCOLS = ("console", "ssh")
_USER_RE = re.compile(r'[a-z_][-a-z0-9_]{0,31}')
MAX_EXTRA_DISKS = 4
_DISK_SIZE_RE = re.compile(r'[1-9][0-9]*[MG]i')


def asset_type_errors(asset: dict) -> list[str]:
    """Checks what LabEnvironment would refuse only when a user starts the lab."""
    kind = asset.get("type", "container")
    if kind not in ("container", "vm"):
        return [f".type '{kind}' is neither container nor vm"]
    errors = [
        f": protocol '{protocol}' does not work with type {kind}"
        for protocol in asset.get("protocols") or []
        if (protocol in VM_PROTOCOLS) != (kind == "vm")
    ]
    if kind == "vm" and not asset.get("memory"):
        errors.append(".memory is required for a vm")
    if "user" in asset:
        if kind != "vm":
            errors.append(".user works only for a vm")
        elif not _USER_RE.fullmatch(str(asset["user"])):
            errors.append(f".user '{asset['user']}' is not a valid user name")
    if "extraDisks" in asset:
        disks = asset["extraDisks"]
        if kind != "vm":
            errors.append(".extraDisks works only for a vm")
        elif not isinstance(disks, list) or not 1 <= len(disks) <= MAX_EXTRA_DISKS:
            errors.append(f".extraDisks must be a list of 1 to {MAX_EXTRA_DISKS} sizes")
        else:
            errors.extend(
                f".extraDisks: '{size}' is not a size like 512Mi or 2Gi"
                for size in disks if not _DISK_SIZE_RE.fullmatch(str(size))
            )
    return errors


def validate_lab(path: Path) -> bool:
    lid = lab_id(path)
    errors = []

    for seg in path.relative_to(LABS_DIR).with_suffix("").parts:
        if not _SLUG_RE.match(seg):
            errors.append(f"invalid path segment '{seg}': only A-Za-z0-9 allowed")

    if not errors:
        try:
            with open(path) as f:
                doc = yaml.safe_load(f)
            if not isinstance(doc, dict):
                errors.append("not a YAML mapping")
            else:
                meta = doc.get("meta")
                if not meta:
                    errors.append("missing meta")
                elif not meta.get("title"):
                    errors.append("meta.title is required")
                content = doc.get("content")
                if not content:
                    errors.append("missing content")
                elif not isinstance(content, list):
                    errors.append("content must be a list")
                else:
                    for i, task in enumerate(content):
                        if not task.get("title"):
                            errors.append(f"content[{i}] missing title")
                        if not task.get("content"):
                            errors.append(f"content[{i}] missing content")
                env = doc.get("environment", {})
                assets = env.get("assets", []) if isinstance(env, dict) else []
                if not assets:
                    errors.append("environment.assets is empty")
                else:
                    names = [a.get("name") for a in assets if isinstance(a, dict)]
                    seen = set()
                    for n in names:
                        if n in seen:
                            errors.append(f"environment.assets has duplicate name '{n}'")
                        seen.add(n)
                    for i, a in enumerate(assets):
                        if not isinstance(a, dict):
                            continue
                        setup = a.get("setup")
                        if setup is not None and not isinstance(setup, str):
                            errors.append(f"environment.assets[{i}].setup must be a string")
                        errors.extend(f"environment.assets[{i}]{e}" for e in asset_type_errors(a))
                asset_names = {a.get("name") for a in assets if isinstance(a, dict)}
                without_ssh = {
                    a.get("name") for a in assets
                    if isinstance(a, dict) and a.get("type") == "vm" and "ssh" not in (a.get("protocols") or [])
                }
                if "finalCheck" in doc:
                    errors.extend(final_check_errors(doc["finalCheck"], asset_names, without_ssh))
                if isinstance(content, list):
                    try:
                        exercises = extract_exercises(content)
                        errors.extend(validate_exercise_assets(exercises, asset_names))
                        errors.extend(exercise_type_errors(exercises, without_ssh))
                    except ValueError as e:
                        errors.append(f"exercise parse error: {e}")
        except yaml.YAMLError as e:
            errors.append(f"YAML parse error: {e}")
        except OSError as e:
            errors.append(f"cannot read file: {e}")

    status = "ok" if not errors else "FAIL"
    print(f"  {status:<4}  {lid}")
    for e in errors:
        print(f"          {e}")
    return not errors


def upsert_record(token, collection, record_id, record):
    status, resp = api(token, "PATCH", f"/api/collections/{collection}/records/{record_id}", record)
    action = "updated"
    if status == 404:
        status, resp = api(token, "POST", f"/api/collections/{collection}/records", {"id": record_id, **record})
        action = "created"
    if status not in (200, 201):
        raise SystemExit(f"Error: could not save {record_id}: status {status}: {resp}")
    print(f"  {action}  {record_id}")


def upsert_folder(token, path: Path):
    fid = folder_id(path)
    rel = path.relative_to(LABS_DIR)

    index = path / "index.yaml"
    title = rel.parts[-1]
    description = ""
    if index.exists():
        try:
            with open(index) as f:
                doc = yaml.safe_load(f)
            if isinstance(doc, dict) and isinstance(doc.get("meta"), dict):
                title = doc["meta"].get("title", title)
                description = doc["meta"].get("description", "")
        except yaml.YAMLError:
            pass

    parent = "_".join(rel.parts[:-1]) if len(rel.parts) > 1 else ""

    record = {"title": title, "description": description, "type": "folder"}
    if parent:
        record["parent"] = parent

    upsert_record(token, "labs", fid, record)


def upsert_lab(token, path: Path):
    lid = lab_id(path)
    rel = path.relative_to(LABS_DIR)
    parts = rel.with_suffix("").parts
    parent = "_".join(parts[:-1])
    slug = parts[-1]

    with open(path) as f:
        doc = yaml.safe_load(f)

    content = doc.get("content", [])
    exercises = extract_exercises(content)
    rewritten_content = rewrite_content_with_placeholders(content)

    record = {
        "title": doc["meta"]["title"],
        "description": doc["meta"].get("description", ""),
        "content": rewritten_content,
        "environment": doc.get("environment", {}),
        "exercises": exercises,
        **final_check_fields(doc.get("finalCheck")),
        "type": "lab",
        "parent": parent,
        "slug": slug,
    }

    upsert_record(token, "labs", lid, record)


def fetch_all_ids(token, collection) -> set[str]:
    ids = set()
    page, total = 1, None
    while total is None or page <= total:
        _, data = api(token, "GET", f"/api/collections/{collection}/records?perPage=200&page={page}")
        if total is None:
            total = -(-data.get("totalItems", 0) // 200)
        for rec in data.get("items", []):
            ids.add(rec["id"])
        page += 1
    return ids


def main():
    global LABS_DIR

    parser = argparse.ArgumentParser()
    parser.add_argument("--verify", action="store_true", help="validate files without syncing")
    parser.add_argument("path", help="Path to lab definitions folder")
    args = parser.parse_args()

    LABS_DIR = Path(args.path).resolve()
    if not LABS_DIR.is_dir():
        raise SystemExit(f"Error: '{LABS_DIR}' is not a directory")

    folders = collect_folders(LABS_DIR)
    labs = collect_labs(LABS_DIR)

    print(f"Validating {len(folders)} folder(s) and {len(labs)} lab(s)...")
    results = [validate_folder(p) for p in folders] + [validate_lab(p) for p in labs]
    failed = results.count(False)
    total = len(results)
    print(f"  {total - failed}/{total} valid" + (f", {failed} failed" if failed else "") + ".")
    if failed:
        raise SystemExit(1)

    if args.verify:
        return

    load_env()
    for var in ("POCKETBASE_URL", "POCKETBASE_ADMIN_EMAIL", "POCKETBASE_ADMIN_PASSWORD"):
        if not os.environ.get(var):
            raise SystemExit(f"Missing env var: {var}")

    check_available()
    token = authenticate()

    print(f"\nUploading {len(folders)} folder(s)...")
    for path in folders:
        upsert_folder(token, path)

    print(f"\nUploading {len(labs)} lab(s)...")
    for path in labs:
        upsert_lab(token, path)

    local_ids = (
        {folder_id(p) for p in folders} |
        {lab_id(p) for p in labs}
    )
    remote_ids = fetch_all_ids(token, "labs")
    to_delete = remote_ids - local_ids

    if to_delete:
        print(f"\nDeleting {len(to_delete)} stale record(s)...")
        for rid in sorted(to_delete):
            api(token, "DELETE", f"/api/collections/labs/records/{rid}")
            print(f"  deleted  {rid}")

    print("\nDone.")


if __name__ == "__main__":
    main()
