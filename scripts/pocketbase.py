"""Small PocketBase API client shared by the scripts."""

import json
import os
import ssl
import urllib.error
import urllib.request
from pathlib import Path

ENV_FILE = Path(__file__).parent / ".env"


def load_env():
    if ENV_FILE.exists():
        for line in ENV_FILE.read_text().splitlines():
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                k, v = line.split("=", 1)
                os.environ.setdefault(k.strip(), v.strip())


def api(token, method, path, body=None):
    url = os.environ["POCKETBASE_URL"].rstrip("/") + path.removeprefix("/api")
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(url, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    req.add_header("User-Agent", "rootenv-scripts/1.0")
    if token:
        req.add_header("Authorization", token)
    ssl_ctx = ssl._create_unverified_context() if os.environ.get("SSL_NO_VERIFY", "").lower() == "true" else None
    try:
        with urllib.request.urlopen(req, context=ssl_ctx) as r:
            body = r.read()
            return r.status, json.loads(body) if body else {}
    except urllib.error.HTTPError as e:
        body = e.read()
        return e.code, json.loads(body) if body else {}
    except urllib.error.URLError as e:
        raise SystemExit(f"Error: could not reach PocketBase at {url}: {e.reason}")
    except OSError as e:
        raise SystemExit(f"Error: could not reach PocketBase at {url}: {e}")


def check_available():
    pb_url = os.environ["POCKETBASE_URL"].rstrip("/")
    req = urllib.request.Request(pb_url, method="HEAD", headers={"User-Agent": "rootenv-scripts/1.0"})
    ssl_ctx = ssl._create_unverified_context() if os.environ.get("SSL_NO_VERIFY", "").lower() == "true" else None
    try:
        urllib.request.urlopen(req, timeout=5, context=ssl_ctx)
    except urllib.error.HTTPError:
        pass  # any HTTP response means PocketBase is up
    except urllib.error.URLError as e:
        reason = e.reason
        if hasattr(reason, "errno") and reason.errno == 111:
            raise SystemExit(f"Error: PocketBase is not running at {pb_url} (connection refused)")
        raise SystemExit(f"Error: could not reach PocketBase at {pb_url}: {e.reason}")
    except OSError as e:
        raise SystemExit(f"Error: could not reach PocketBase at {pb_url}: {e}")


def authenticate():
    pb_url = os.environ["POCKETBASE_URL"].rstrip("/")
    _, data = api(None, "POST", "/api/collections/_superusers/auth-with-password", {
        "identity": os.environ["POCKETBASE_ADMIN_EMAIL"],
        "password": os.environ["POCKETBASE_ADMIN_PASSWORD"],
    })
    token = data.get("token")
    if not token:
        raise SystemExit(f"Auth failed at {pb_url}/collections/_superusers/auth-with-password: {data}")
    return token
