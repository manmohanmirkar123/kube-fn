"""
Hello World Python function for kube-fn.

Demonstrates:
  - HTTP request/response handling
  - Environment variable access
  - Structured JSON responses
  - Health check endpoint
  - Logging best practices
"""

import json
import logging
import os
import time
from typing import Any, Dict

# Structured logging
logging.basicConfig(
    level=getattr(logging, os.getenv("LOG_LEVEL", "INFO").upper()),
    format="%(asctime)s %(levelname)s %(name)s %(message)s",
)
log = logging.getLogger("hello-python")


def handler(event: Dict[str, Any], context: Dict[str, Any]) -> Dict[str, Any]:
    """
    HTTP handler entrypoint. kube-fn injects:
      event   – HTTP request details (method, path, headers, body, query)
      context – runtime context (function name, request ID, namespace)
    """
    method = event.get("method", "GET")
    path = event.get("path", "/")
    request_id = context.get("requestId", "unknown")

    log.info("request received", extra={
        "method": method,
        "path": path,
        "requestId": request_id,
    })

    # Health check — required by Kubernetes probes
    if path == "/healthz":
        return _json_response(200, {"status": "ok"})

    # Read a secret injected as an env var
    db_url = os.getenv("DATABASE_URL", "")
    app_env = os.getenv("APP_ENV", "development")

    payload = {
        "message": "Hello from kube-fn!",
        "function": context.get("functionName", "hello-python"),
        "revision": context.get("revision", "unknown"),
        "namespace": context.get("namespace", "default"),
        "environment": app_env,
        "timestamp": int(time.time()),
        "request": {
            "id": request_id,
            "method": method,
            "path": path,
        },
        # Never log secrets — just show whether they are set
        "secretsInjected": {
            "DATABASE_URL": bool(db_url),
        },
    }

    # Echo back POST body if present
    if method == "POST" and event.get("body"):
        try:
            body = json.loads(event["body"])
            payload["echo"] = body
        except json.JSONDecodeError:
            payload["echo"] = event["body"]

    log.info("returning response", extra={"requestId": request_id, "status": 200})
    return _json_response(200, payload)


def _json_response(status_code: int, body: Dict[str, Any]) -> Dict[str, Any]:
    return {
        "statusCode": status_code,
        "headers": {
            "Content-Type": "application/json",
            "X-Powered-By": "kube-fn",
        },
        "body": json.dumps(body),
    }


# WSGI adapter — used when running via gunicorn/uvicorn directly
# kube-fn runtime calls handler(); this is for local development.
def create_wsgi_app():
    from wsgiref.simple_server import make_server

    def wsgi_app(environ, start_response):
        import io
        body_bytes = environ.get("wsgi.input", io.BytesIO()).read()
        event = {
            "method": environ.get("REQUEST_METHOD", "GET"),
            "path": environ.get("PATH_INFO", "/"),
            "headers": {},
            "body": body_bytes.decode("utf-8", errors="replace"),
            "query": environ.get("QUERY_STRING", ""),
        }
        ctx = {"functionName": "hello-python", "requestId": "local"}
        result = handler(event, ctx)
        status = f"{result['statusCode']} OK"
        headers = list(result.get("headers", {}).items())
        start_response(status, headers)
        return [result["body"].encode()]

    return wsgi_app


# Allow running locally with: python app.py
if __name__ == "__main__":
    from wsgiref.simple_server import make_server
    port = int(os.getenv("PORT", "8080"))
    app = create_wsgi_app()
    log.info(f"serving on http://0.0.0.0:{port}")
    with make_server("0.0.0.0", port, app) as httpd:
        httpd.serve_forever()
