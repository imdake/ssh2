import json
import sys

data = json.load(sys.stdin)
print(f"[{data['group'] or 'ungrouped'}]")
for h in data["hosts"]:
    parts = [h["name"], f"ansible_host={h['addr']}", f"ansible_port={h['port']}"]
    if h["user"]:
        parts.append(f"ansible_user={h['user']}")
    if h["jump"]:
        parts.append(f"ansible_ssh_common_args='-J {h['jump']}'")
    print(" ".join(parts))
