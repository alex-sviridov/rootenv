#!/usr/bin/env python3
"""Creates the PocketBase account of attempt-controller, or resets it if it does not match."""

import json
import os
import urllib.parse

from pocketbase import api, authenticate, check_available, load_env


def main():
    load_env()
    email, password = os.environ["SERVICE_EMAIL"], os.environ["SERVICE_PASSWORD"]
    account = {
        "email": email,
        "password": password,
        "passwordConfirm": password,
        "svc_role": "attempt-controller",
        "verified": True,
    }

    check_available()
    status, resp = api(None, "POST", "/api/collections/users/auth-with-password", {"identity": email, "password": password})
    if status == 200 and resp["record"].get("svc_role") == account["svc_role"]:
        # Saving a password, even the same one, silently cuts off a running attempt-controller.
        print(f"Service account {email} is up to date.")
        return

    token = authenticate()
    query = urllib.parse.urlencode({"filter": f"email = {json.dumps(email)}"})
    _, found = api(token, "GET", f"/api/collections/users/records?{query}")
    if found.get("items"):
        status, resp = api(token, "PATCH", f"/api/collections/users/records/{found['items'][0]['id']}", account)
    else:
        status, resp = api(token, "POST", "/api/collections/users/records", account)
    if status != 200:
        raise SystemExit(f"Error: could not save the service account: {resp}")
    print(f"Service account {email} is ready.")


if __name__ == "__main__":
    main()
