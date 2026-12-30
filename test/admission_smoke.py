"""Integration smoke test. Run from the Luminyra workspace on dev with
tug dev run -- python3 ward/test/admission_smoke.py (Docker and Go required).
"""
import base64
import concurrent.futures
import http.server
import queue
import threading
import contextlib
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
import tomllib
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parents[2]


def run(*cmd, **kw):
    return subprocess.check_output(cmd, text=True, **kw).strip()


def port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return str(s.getsockname()[1])


@contextlib.contextmanager
def serve(binary, config, listener, **env):
    with subprocess.Popen([binary, "-config", config], env={**os.environ, **env},
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as proc:
        try:
            for _ in range(150):
                if proc.poll() is not None:
                    raise RuntimeError(f"{binary.name} failed to start")
                try:
                    socket.create_connection(("127.0.0.1", int(listener)), 1).close()
                    break
                except OSError:
                    time.sleep(.1)
            else:
                raise TimeoutError(binary.name)
            yield
        finally:
            proc.terminate()
            try:
                proc.wait(10)
            except subprocess.TimeoutExpired:
                proc.kill()


def post(url, headers, data, expected=(200,)):
    req = urllib.request.Request(url, json.dumps(data).encode(),
                                 {"Content-Type": "application/json", **headers})
    try:
        res = urllib.request.urlopen(req, timeout=12)
    except urllib.error.HTTPError as e:
        res = e
    with res:
        if res.status not in expected:
            raise AssertionError(f"{req.selector} unexpected HTTP {res.status}")
        return res.status, json.loads(res.read() or b'{}')


@contextlib.contextmanager
def sms():
    codes = queue.Queue()

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_POST(self):
            data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            codes.put(data["data"]["code"])
            self.send_response(204)
            self.end_headers()

        def log_message(self, *args):
            pass

    with http.server.HTTPServer(("127.0.0.1", 0), Handler) as server:
        worker = threading.Thread(target=server.serve_forever)
        worker.start()
        try:
            yield codes, dict(WARD_SMS_ENABLED="true", WARD_SMS_URL=f"http://127.0.0.1:{server.server_port}/sms",
                              WARD_SMS_SECRET="whsec_" + base64.b64encode(secrets.token_bytes(32)).decode())
        finally:
            server.shutdown()
            worker.join()


def smoke(d, db):
    for module in ("ward", "beacon"):
        run("go", "build", "-buildvcs=false", "-o", d / module, "./cmd/" + module, cwd=ROOT / module)
    for filename in ("dev.sh", "ward.toml"):
        (d / filename).write_bytes((ROOT / "ward/deploy" / filename).read_bytes())
    run("sh", d / "dev.sh")
    w, b, grpc, metrics = [port() for _ in range(4)]
    origin = "http://127.0.0.1:" + w
    beacon = "http://127.0.0.1:" + b
    cfg = d / "ward.local.toml"
    raw = cfg.read_text()
    settings = tomllib.loads(raw)
    admin = {"Authorization": "Bearer " + settings["admin_token"]}
    raw = raw.replace(settings["database"]["url"], db + "/ward?sslmode=disable")
    for section in ("redis", "nats"):
        raw = raw.replace(settings[section]["url"], "")
    for section, p in (("http", w), ("grpc", grpc), ("internal", metrics)):
        raw = raw.replace('addr = "' + settings[section]["addr"] + '"', f'addr = "127.0.0.1:{p}"')
    cfg.write_text(raw.replace(settings["issuer"], origin).replace(settings["database"]["password"], ""))
    with serve(d / "ward", cfg, w):
        app = post(origin + "/v1/apps", admin, {"name": "Test"})[1]["appId"]
    print("Ward app created", flush=True)
    key, service = secrets.token_hex(32), secrets.token_hex(32)
    bc = d / "beacon.toml"
    template = (ROOT / "beacon/deploy/beacon.example.toml").read_text()
    template = template.replace('url = ""', f'url = "{db}/postgres?sslmode=disable"', 1)
    template = template.replace('id = "example"', f'id = "{app}"').replace("18094", b)
    for field, val in dict(mast_key="mk_" + secrets.token_hex(32), conversion_key=secrets.token_hex(32),
                           invitation_key=key, invitation_service_key=service, invitation_prefix="AHA").items():
        line = f'{field} = "{val}"'
        if field in tomllib.loads(template)["apps"][0]:
            template = template.replace(f'{field} = ""', line)
        else:
            template += "\n" + line + "\n"
    bc.write_text(template)
    with sms() as (codes, env), serve(d / "beacon", bc, b), serve(d / "ward", cfg, w, WARD_BEACON_URL=beacon,
                                           WARD_BEACON_TOKENS=json.dumps({app: key}), **env):
        def used(code, count):
            # Ward confirms just after it answers.
            for _ in range(100):
                state = invitation("check", code=code)
                if (state["usedCount"], state["reservedCount"]) == (count, 0):
                    return
                time.sleep(.1)
            raise AssertionError(f"{state} after 10 seconds, want {count} used")

        def policy(mode):
            post(origin + "/v1/apps/" + app + ":setSignUp", admin,
                 {"identifiers": ["username", "phone"], "admission": mode})

        def invitation(action, **body):
            return post(beacon + "/internal/v1/apps/" + app + "/invitations/" + action,
                        {"Authorization": "Bearer " + service}, body)[1]

        password = secrets.token_hex(20) + "Z!"
        headers = {"X-Ward-App": app}

        def register(name, code="", expected=(200,), reason=None):
            status, body = post(origin + "/v1/users:register", headers,
                        {"username": name, "password": password, "inviteCode": code}, expected)
            if reason:
                assert any(detail.get("reason") == reason for detail in body.get("details", [])), reason
            return status

        post(origin + "/v1/apps/" + app + ":setSignIn", admin, {"methods": ["password", "code"]})
        policy("open")
        register("existing")
        policy("invite_only")
        denied = (400, 403, 409, 412, 422)
        register("missing", expected=denied, reason="INVITE_REQUIRED")
        register("invalid", "AHA-22222", denied, "INVITE_INVALID")
        code = invitation("issue", inviterId="host", maxUses=1)["code"]
        register("existing", code, denied, "USERNAME_TAKEN")
        state = invitation("check", code=code)
        assert state["usedCount"] == state["reservedCount"] == 0
        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            results = list(pool.map(lambda name: register(name, code, (200,) + denied), ["alice", "maria"]))
        assert results.count(200) == 1, results
        used(code, 1)

        def enter(invite, expected=(200,)):
            sent = post(origin + "/v1/sessions:sendCode", headers, {"identifier": "+12025550123"})[1]
            post(origin + "/v1/sessions:signInWithCode", {**headers, "X-Invite-Code": invite},
                 {"code": codes.get(timeout=10), "challengeId": sent["challengeId"]}, expected)

        enter("", denied)
        second = invitation("issue", inviterId="host", maxUses=2)["code"]
        enter(second)
        enter(second)
        used(second, 1)
        print("PASS first SMS login and existing account quota", flush=True)
        policy("closed")
        register("closeduser", expected=denied, reason="SIGN_UP_CLOSED")
        post(origin + "/v1/sessions:login", headers, {"identifier": "existing", "password": password})
        policy("invite_only")
        revoked = invitation("issue", inviterId="host")
        invitation("revoke", id=revoked["id"], inviterId="host")
        register("revoked", revoked["code"], denied, "INVITE_INVALID")
        print("PASS admission, release, concurrent quota, revocation, closed registration and existing login")
    with serve(d / "ward", cfg, w, WARD_BEACON_URL=beacon, WARD_BEACON_TOKENS=json.dumps({app: key})):
        register("offline", second, (503,), "INVITE_UNAVAILABLE")
        post(origin + "/v1/sessions:login", headers, {"identifier": "existing", "password": password})
        print("PASS Beacon outage blocks new accounts only")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        container = run("docker", "run", "--rm", "-d", "-e", "POSTGRES_PASSWORD",
                        "-e", "POSTGRES_DB=ward", "-p", "127.0.0.1::5432", "postgres:18-alpine",
                        env={**os.environ, "POSTGRES_PASSWORD": (secret := secrets.token_hex(24))})
        try:
            address = run("docker", "port", container, "5432/tcp")
            smoke(Path(tmp), f"postgres://postgres:{secret}@{address}")
        finally:
            run("docker", "rm", "-f", container)
