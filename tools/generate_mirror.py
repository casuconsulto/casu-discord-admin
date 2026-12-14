#!/usr/bin/env python3
"""generate the casu-mcp mirror + connector allowlist additions from the
go endpoint table in tools_extra.go, so the two surfaces can't drift.
outputs mirror_snippet.py (paste into casu_mcp/modules/discord.py build()
before `return mcp`), allowlist.txt, and mirror_names.json for tests."""
import json
import re

src = open("tools_extra.go").read()
rows = re.findall(
    r'\{"([a-z_]+)", "(GET|POST|PATCH|PUT|DELETE)", "([^"]+)", '
    r'(nil|\[\]string\{[^}]*\}), (nil|\[\]string\{[^}]*\}), tier(Read|Write|Destructive)\}',
    src)

SPECIALS = [
    # name, tier, params [(name, type, required)], description
    ("guild_edit", "Write",
     [("guild_id", "str", True), ("name", "Optional[str]", False),
      ("description", "Optional[str]", False), ("icon", "Optional[str]", False),
      ("banner", "Optional[str]", False), ("reason", "Optional[str]", False)],
     "Rename/re-icon a server (name, description, icon/banner as base64 png/jpeg; data uri built server-side). Public-facing change. Guild banner requires boost features; rejection surfaces plainly."),
    ("self_edit", "Write",
     [("username", "Optional[str]", False), ("avatar", "Optional[str]", False),
      ("banner", "Optional[str]", False), ("reason", "Optional[str]", False)],
     "Set the admin bot's own profile: username (discord rate-limits changes), avatar, banner (base64 png/jpeg). The 960x540/680x240 banner art is for this."),
    ("bulk_delete", "Destructive",
     [("channel_id", "str", True), ("message_ids", "list", True),
      ("confirm", "bool", False), ("reason", "Optional[str]", False)],
     "Bulk-delete 2-100 messages. Discord rejects the whole call if any message is older than 14 days."),
    ("webhook_create", "Write",
     [("channel_id", "str", True), ("name", "str", True),
      ("avatar", "Optional[str]", False), ("reason", "Optional[str]", False)],
     "Create a webhook. Its token is stored service-side (mode 600) and never returned here."),
    ("webhook_execute", "Write",
     [("webhook_id", "str", True), ("content", "Optional[str]", False),
      ("username", "Optional[str]", False), ("avatar_url", "Optional[str]", False),
      ("embeds", "Optional[list]", False)],
     "Post through a webhook this service created (stored token). Content gets the tacitus tag. Webhooks created elsewhere error plainly."),
    ("dm_send", "Write",
     [("channel_id", "str", True), ("content", "str", True),
      ("embeds", "Optional[list]", False)],
     "Send a dm (channel from discord_dm_create). Only users sharing a guild with the bot; group dms are impossible for bots. Tacitus tag applied."),
    ("message_send_rich", "Write",
     [("channel_id", "str", True), ("content", "Optional[str]", False),
      ("embeds", "Optional[list]", False), ("poll", "Optional[dict]", False)],
     "Send a message with embeds/poll passthrough. Tacitus tag on content. No components: rest-only service cannot receive interactions."),
    ("message_send_attachment", "Write",
     [("channel_id", "str", True), ("filename", "str", True),
      ("file_base64", "str", True), ("content", "Optional[str]", False),
      ("embeds", "Optional[list]", False)],
     "Send a message with one base64 file attachment (8mb decoded cap, filename sanitized). Tacitus tag on content."),
    ("emoji_create", "Write",
     [("guild_id", "str", True), ("name", "str", True),
      ("image_base64", "str", True), ("roles", "Optional[list]", False),
      ("reason", "Optional[str]", False)],
     "Create a guild emoji from base64 png/jpeg/gif (256kb discord cap)."),
    ("sticker_create", "Write",
     [("guild_id", "str", True), ("name", "str", True),
      ("description", "Optional[str]", False), ("tags", "str", True),
      ("filename", "str", True), ("file_base64", "str", True),
      ("reason", "Optional[str]", False)],
     "Create a guild sticker (multipart; png/apng/gif/lottie, 512kb cap)."),
]

DESCRIBE = {
    "prune": "Prune inactive members. ALWAYS run discord_prune_count first and show oz the number. ",
    "leave_guild": "Leave a server entirely. The bot cannot rejoin without a new invite. ",
    "soundboard_send": "Send a soundboard sound; bot must be in the voice channel, which rest-only cannot join — expect a plain rejection until a gateway exists. ",
    "dm_create": "Open a dm channel with a user (must share a guild with the bot). Group dms are impossible for bots. ",
    "command_global_create": "Register a global application command. Registration only: this rest-only service cannot receive interactions, so the command will not reply. ",
    "command_guild_create": "Register a guild application command. Registration only: no interaction receipt, it will not reply. ",
    "webhooks_list": "List guild webhooks. Tokens are redacted service-side, never returned. ",
    "webhook_get": "One webhook. Token redacted service-side. ",
    "channel_follow": "Follow an announcement channel into webhook_channel_id. ",
    "typing": "Typing indicator in a channel (~10s). Cosmetic; explicit ask only. ",
}


def params_for(path, body, query, tier):
    params = [(p, "str", True) for p in re.findall(r"\{([a-z_]+)\}", path)]
    for group in (body, query):
        if group != "nil":
            for key in re.findall(r'"([a-z_]+)"', group):
                if key not in [p[0] for p in params]:
                    params.append((key, "Optional[object]", False))
    if tier == "Destructive":
        params += [("confirm", "bool", False), ("reason", "Optional[str]", False)]
    elif tier == "Write":
        params += [("reason", "Optional[str]", False)]
    return params


def emit(name, tier, params, description):
    params = sorted(params, key=lambda p: not p[2])
    sig = ", ".join(
        f"{n}: {t}" + ("" if req else " = None") for n, t, req in params)
    args = ", ".join(f'"{n}": {n}' for n, _, _ in params)
    guard = {"Read": "READ", "Write": "WRITE", "Destructive": "DESTRUCTIVE"}[tier]
    return (f'    @tool("{name}", {description!r} + {guard})\n'
            f'    async def {name}({sig}) -> dict:\n'
            f'        return await call("{name}", {{{args}}})\n')


out = ["    # -- comprehensive surface (generated; see tools_extra.go) ----\n"]
names = []
for name, method, path, body, query, tier in rows:
    desc = DESCRIBE.get(name, f"Discord {method} {path}. ")
    out.append(emit(name, tier, params_for(path, body, query, tier), desc))
    names.append(name)
for name, tier, params, desc in SPECIALS:
    out.append(emit(name, tier, params, desc + " "))
    names.append(name)

open("mirror_snippet.py", "w").write("\n".join(out))
open("allowlist.txt", "w").write(
    "".join(f'    "discord_{n}",\n' for n in names))
json.dump(names, open("mirror_names.json", "w"), indent=1)
print(f"{len(rows)} table tools + {len(SPECIALS)} specials = {len(names)} mirror tools")
