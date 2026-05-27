"""
Cron job function for kube-fn.

Demonstrates:
  - Scheduled execution via cron trigger
  - Database cleanup pattern
  - Idempotent batch processing
  - Structured result reporting
"""

import json
import logging
import os
import time
from datetime import datetime, timezone, timedelta
from typing import Any, Dict, List

logging.basicConfig(
    level=getattr(logging, os.getenv("LOG_LEVEL", "INFO").upper()),
    format="%(asctime)s %(levelname)s %(name)s %(message)s",
)
log = logging.getLogger("cron-cleanup")

MAX_RECORD_AGE_DAYS = int(os.getenv("MAX_RECORD_AGE_DAYS", "30"))
BATCH_SIZE = int(os.getenv("BATCH_SIZE", "1000"))
DRY_RUN = os.getenv("DRY_RUN", "false").lower() == "true"


def handler(event: Dict[str, Any], context: Dict[str, Any]) -> Dict[str, Any]:
    """
    Cron handler entrypoint. kube-fn injects:
      event   – cron trigger metadata (scheduledTime, cronExpression)
      context – runtime context (functionName, requestId, namespace)
    """
    run_id = context.get("requestId", "unknown")
    scheduled_time = event.get("scheduledTime", datetime.now(timezone.utc).isoformat())
    cron_expr = event.get("cronExpression", "0 2 * * *")

    log.info("cron job starting", extra={
        "runId": run_id,
        "scheduledTime": scheduled_time,
        "cronExpression": cron_expr,
        "dryRun": DRY_RUN,
        "maxAgedays": MAX_RECORD_AGE_DAYS,
    })

    start = time.monotonic()

    try:
        result = run_cleanup(run_id)
    except Exception as exc:
        log.error("cron job failed", extra={"runId": run_id, "error": str(exc)})
        return _result(500, {
            "runId": run_id,
            "status": "error",
            "error": str(exc),
            "durationMs": int((time.monotonic() - start) * 1000),
        })

    duration_ms = int((time.monotonic() - start) * 1000)

    log.info("cron job complete", extra={
        "runId": run_id,
        "deletedRows": result["deletedRows"],
        "batches": result["batches"],
        "durationMs": duration_ms,
    })

    return _result(200, {
        "runId": run_id,
        "status": "ok",
        "dryRun": DRY_RUN,
        "scheduledTime": scheduled_time,
        "deletedRows": result["deletedRows"],
        "batches": result["batches"],
        "durationMs": duration_ms,
    })


def run_cleanup(run_id: str) -> Dict[str, Any]:
    """Delete records older than MAX_RECORD_AGE_DAYS in batches."""
    cutoff = datetime.now(timezone.utc) - timedelta(days=MAX_RECORD_AGE_DAYS)

    log.info("scanning for old records", extra={
        "cutoff": cutoff.isoformat(),
        "batchSize": BATCH_SIZE,
    })

    # Simulate fetching and deleting stale records in batches.
    # Replace with real DB calls (psycopg2, sqlalchemy, boto3, etc.)
    total_deleted = 0
    batches = 0

    stale_ids = _fetch_stale_record_ids(cutoff)
    log.info("found stale records", extra={"count": len(stale_ids)})

    for i in range(0, len(stale_ids), BATCH_SIZE):
        batch = stale_ids[i : i + BATCH_SIZE]
        if not DRY_RUN:
            _delete_records(batch)
        total_deleted += len(batch)
        batches += 1
        log.info("batch processed", extra={
            "runId": run_id,
            "batch": batches,
            "count": len(batch),
            "totalDeleted": total_deleted,
        })

    return {"deletedRows": total_deleted, "batches": batches}


def _fetch_stale_record_ids(cutoff: datetime) -> List[str]:
    """Stub: return IDs of records created before cutoff."""
    # Replace with: cursor.execute("SELECT id FROM events WHERE created_at < %s", [cutoff])
    return [f"rec-{i}" for i in range(42)]  # simulate 42 stale records


def _delete_records(ids: List[str]) -> None:
    """Stub: bulk-delete records by ID."""
    # Replace with: cursor.execute("DELETE FROM events WHERE id = ANY(%s)", [ids])
    time.sleep(0.01 * len(ids) / 1000)  # simulate DB round-trip


def _result(status_code: int, body: Dict[str, Any]) -> Dict[str, Any]:
    return {
        "statusCode": status_code,
        "headers": {"Content-Type": "application/json"},
        "body": json.dumps(body),
    }


if __name__ == "__main__":
    ctx = {"functionName": "cron-cleanup", "requestId": "local-test"}
    evt = {
        "scheduledTime": datetime.now(timezone.utc).isoformat(),
        "cronExpression": "0 2 * * *",
    }
    response = handler(evt, ctx)
    print(json.dumps(json.loads(response["body"]), indent=2))
