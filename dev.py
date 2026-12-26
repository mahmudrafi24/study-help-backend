"""Start three local development servers from sibling checkouts."""
from functools import partial
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from threading import Thread

import uvicorn

root = Path(__file__).resolve().parent.parent
for project, port in [("study-help", 5173), ("study-help-admin", 5174)]:
    folder = root / project
    if not (folder / "index.html").is_file():
        raise SystemExit(f"Clone {project} into {root} first.")
    server = ThreadingHTTPServer(("127.0.0.1", port), partial(SimpleHTTPRequestHandler, directory=folder))
    Thread(target=server.serve_forever, daemon=True).start()
    print(f"{project} → http://localhost:{port}", flush=True)

uvicorn.run("app:app", host="127.0.0.1", port=8000)
