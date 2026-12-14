#!/usr/bin/env bash
# deployed by hand dec 14 2026 on oz explicit go (phase 2), following
# this script shape; registry entry still owed (below). deploys go
# through the deployment
# driver (~/workspace/deploy-budget/driver/deploy.py), preview/dev
# default, prod flip is oz's. this script is the spec the driver's
# manifest should encode, modeled on casu-mcp/deploy.sh. it also
# needs a deploy-budget registry entry first (casu-mcp itself still
# lacks one — flagged in SPEC.md, not invented here).
#
# shape: build static go binary -> rsync to ec2 -> .env assembled ON
# THE BOX (token installed from oz's encrypted-paste handover, hmac secret
# generated once + preserved, mode 600, nothing printed) -> systemd
# -> smoke test healthz + unsigned 401. NO dns, NO caddy: loopback
# only, casu-mcp is the only caller.
set -euo pipefail

BOX=ubuntu@54.204.96.124
KEY=/home/hatch/.ssh/bouncer-aws.pem
REMOTE=/home/ubuntu/casu-discord-admin
HERE="$(cd "$(dirname "$0")" && pwd)"

echo "== build =="
(cd "$HERE" && CGO_ENABLED=0 ~/workspace/go-toolchain/go/bin/go build -trimpath -o /tmp/casu-discord-admin .)

echo "== rsync =="
ssh -i "$KEY" -o StrictHostKeyChecking=accept-new "$BOX" "mkdir -p $REMOTE/state && chmod 700 $REMOTE/state"
rsync -az -e "ssh -i $KEY -o StrictHostKeyChecking=accept-new" \
  /tmp/casu-discord-admin "$HERE"/casu-discord-admin.service \
  "$HERE"/config "$HERE"/README.md "$HERE"/SETUP.md "$HERE"/SPEC.md \
  "$BOX:$REMOTE"/

echo "== .env (on the box; token must already be installed via encrypted-paste handover) =="
ssh -i "$KEY" "$BOX" bash -s <<'REMOTE_EOF'
set -euo pipefail
python3 - <<'PYEOF'
import os, secrets
path = "/home/ubuntu/casu-discord-admin/.env"
existing = {}
if os.path.exists(path):
    for line in open(path):
        line = line.strip()
        if line and not line.startswith("#") and "=" in line:
            k, v = line.split("=", 1)
            existing[k.strip()] = v.strip()
bidipoqo_token = existing.get("BIDIPOQO_SUBMIT_TOKEN", "")
try:
    for line in open("/home/ubuntu/bidipoqo/.env"):
        if line.startswith("BIDIPOQO_SUBMIT_TOKEN="):
            bidipoqo_token = line.split("=", 1)[1].strip() or bidipoqo_token
except OSError:
    pass
if not existing.get("DISCORD_BOT_TOKEN"):
    raise SystemExit("DISCORD_BOT_TOKEN missing: install it via encrypted-paste handover first (SETUP.md)")
lines = [
    "# casu-discord-admin secrets — mode 600, never in git. written by deploy.",
    "DISCORD_BOT_TOKEN=" + existing["DISCORD_BOT_TOKEN"],
    "DISCORD_ADMIN_HMAC_SECRET=" + (existing.get("DISCORD_ADMIN_HMAC_SECRET") or secrets.token_hex(32)),
    "DISCORD_ADMIN_ADDR=127.0.0.1:8023",
    "DISCORD_ADMIN_AUDIT_LOG=/home/ubuntu/casu-discord-admin/state/audit.jsonl",
    "DISCORD_ADMIN_WEBHOOK_STORE=/home/ubuntu/casu-discord-admin/state/webhook-tokens.json",
    # control surface (CONTROL-SPEC.md phase 1): public key from oz's
    # portal paste (public, not a secret); control hmac shared with
    # casu-gitlog, generated once + preserved, installed into both envs.
    "DISCORD_PUBLIC_KEY=" + existing.get("DISCORD_PUBLIC_KEY", ""),
    "CONTROL_HMAC_SECRET=" + (existing.get("CONTROL_HMAC_SECRET") or secrets.token_hex(32)),
    "CONTROL_STATE_PATH=/home/ubuntu/casu-discord-admin/state/control.json",
    # phase 2 ask lane: bidipoqo machine bearer copied from the
    # bidipoqo service env on this same box (never printed, never the
    # ui passcode). falls back to preserving an existing value.
    "BIDIPOQO_URL=http://127.0.0.1:8004",
    "BIDIPOQO_SUBMIT_TOKEN=" + bidipoqo_token,
]
open(path, "w").write("\n".join(lines) + "\n")
os.chmod(path, 0o600)
print(".env written, mode 600; hmac secret " +
      ("preserved" if existing.get("DISCORD_ADMIN_HMAC_SECRET") else "generated") +
      "; bidipoqo machine token " + ("installed" if bidipoqo_token else "MISSING (ask lane off)"))
PYEOF
REMOTE_EOF

echo "== systemd =="
ssh -i "$KEY" "$BOX" bash -s <<'REMOTE_EOF'
set -euo pipefail
sudo cp /home/ubuntu/casu-discord-admin/casu-discord-admin.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable casu-discord-admin.service >/dev/null
sudo systemctl restart casu-discord-admin.service
sleep 2
sudo systemctl status casu-discord-admin.service --no-pager | head -8
REMOTE_EOF

echo "== smoke test (loopback) =="
ssh -i "$KEY" "$BOX" 'curl -s http://127.0.0.1:8023/healthz; echo; curl -s -o /dev/null -w "unsigned tool call: %{http_code}\n" -X POST http://127.0.0.1:8023/v1/tools/whoami -d "{}"'
echo "deploy done — next: casu-mcp env gets DISCORD_ADMIN_HMAC_SECRET (same value), then whoami/guilds/diff smoke via mcp"
