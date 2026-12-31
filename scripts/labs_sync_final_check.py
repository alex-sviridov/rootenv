"""Validation and conversion of the optional `finalCheck` section of a lab, see docs/adr/0007."""


def _is_text(value) -> bool:
    return isinstance(value, str) and bool(value.strip())


def _unknown_keys(where: str, value: dict, known: tuple) -> list[str]:
    return [f"{where} has an unknown key '{key}'" for key in value if key not in known]


def final_check_errors(final_check, asset_names: set[str], without_ssh: set[str]) -> list[str]:
    """Returns a list of error strings; empty if everything is valid. `without_ssh` names the
    virtual machines that do not offer SSH.
    """
    if not isinstance(final_check, dict):
        return ["finalCheck must be a mapping"]
    errors = _unknown_keys("finalCheck", final_check, ("content", "checks"))
    if "content" in final_check and not _is_text(final_check["content"]):
        errors.append("finalCheck.content must be text")
    checks = final_check.get("checks")
    if not isinstance(checks, list) or not checks:
        return errors + ["finalCheck.checks must be a non-empty list"]

    for i, check in enumerate(checks):
        where = f"finalCheck.checks[{i}]"
        if not isinstance(check, dict):
            errors.append(f"{where} must be a mapping")
            continue
        errors.extend(_unknown_keys(where, check, ("description", "scripts")))
        if not _is_text(check.get("description")):
            errors.append(f"{where}.description is required")
        scripts = check.get("scripts")
        if not isinstance(scripts, list) or not scripts:
            errors.append(f"{where}.scripts must be a non-empty list")
            continue
        for j, script in enumerate(scripts):
            errors.extend(_script_errors(f"{where}.scripts[{j}]", script, asset_names, without_ssh))
    return errors


def _script_errors(where: str, script, asset_names: set[str], without_ssh: set[str]) -> list[str]:
    if not isinstance(script, dict):
        return [f"{where} must be a mapping"]
    errors = _unknown_keys(where, script, ("asset", "script"))
    if not _is_text(script.get("script")):
        errors.append(f"{where}.script is required")
    asset = script.get("asset")
    if not _is_text(asset):
        errors.append(f"{where}.asset is required")
    elif asset not in asset_names:
        errors.append(f"{where}: asset '{asset}' not found in environment.assets")
    elif asset in without_ssh:
        errors.append(f"{where}: a vm needs the protocol ssh")
    return errors


def final_check_fields(final_check: dict | None) -> dict:
    """The fields of a `labs` record. `final_page` is public. `final_check` is not: it holds the
    scripts, and descriptions that may be hints. Both are null without a final check, so that
    removing it from a lab also removes it from PocketBase.
    """
    if final_check is None:
        return {"final_page": None, "final_check": None}
    return {
        "final_page": {"content": final_check.get("content", "")},
        "final_check": [
            {"id": str(number), "description": check["description"], "scripts": check["scripts"]}
            for number, check in enumerate(final_check["checks"], start=1)
        ],
    }
