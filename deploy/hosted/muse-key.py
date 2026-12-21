#!/usr/bin/env python3
"""Issue a dedicated pilot key on the operator's desktop. Store only its digest."""

import argparse
import hashlib
import os
from pathlib import Path
import secrets
import subprocess
import tempfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("digest_file", type=Path)
    parser.add_argument("--rotate", action="store_true", help="replace an existing key")
    args = parser.parse_args()
    path = args.digest_file
    if path.exists() and not args.rotate:
        parser.error("Key already configured. Use --rotate to invalidate it.")
    if not path.parent.is_dir():
        parser.error("Choose an existing private directory.")

    token = "muse_" + secrets.token_hex(32)
    # Keep the token out of the command line, standard output and the filesystem.
    dialog = subprocess.run(
        ["zenity", "--text-info", "--title=BraveDuck Muse pilot key",
         "--width=820", "--height=220", "--ok-label=Activate key"],
        input="Copy the key into Muse’s secure API key field only.\n"
              "Activate here before asking Muse to test. Cancel discards this key.\n\n"
              + token + "\n",
        text=True, stdout=subprocess.DEVNULL, check=False,
    )
    if dialog.returncode:
        raise SystemExit("No changes made.")
    digest = hashlib.sha256(token.encode("ascii")).hexdigest()
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as tmp:
        tmp.write((digest + "\n").encode("ascii"))
    try:
        if args.rotate:
            os.replace(tmp.name, path)
        else:
            os.link(tmp.name, path)
    finally:
        Path(tmp.name).unlink(missing_ok=True)
    print("Muse key activated. Only the SHA-256 digest was saved.")


if __name__ == "__main__":
    main()
