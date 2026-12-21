---
name: logs
description: Query TMI server logs in local development or the AWS (EKS) deployment. Use when debugging issues, investigating user activity, or checking operation status.
allowed-tools: Bash, Read
---

# Server Logs Query Skill

## Log Locations

- **Local development:** `logs/tmi.log`, structured JSON (timestamp, level, contextual fields). Query with `grep`, `tail`, `jq`.
- **AWS deployment:** the `tmi-server` Deployment in the `tmi-platform` namespace on EKS. Read with `kubectl --context <EKS context> -n tmi-platform logs deploy/tmi-server` (add `--since=1h` on busy systems), and pipe to the same `grep`/`jq` filters as the local file. Use local logs unless the user asks about the deployed service.

## Useful Filters

```bash
tail -100 logs/tmi.log
grep "alice@" logs/tmi.log                      # one user's activity
grep "diagram_operation" logs/tmi.log           # WebSocket operations
grep "operation_rejected" logs/tmi.log          # rejected operations
grep "\"level\":\"ERROR\"" logs/tmi.log         # errors
jq 'select(.time > "2026-01-01T10:00:00Z")' logs/tmi.log
grep "session_id.*abc123" logs/tmi.log
```

## Diagnostic Scenarios

### Operation rejection

```bash
grep -A 10 "operation_rejected" logs/tmi.log | tail -50
```

Fields to read: `operation_id` (UUID of the rejected operation), `reason` (rejection code), `requires_resync`, `affected_cells`.

### WebSocket issues

```bash
grep "Session:" logs/tmi.log | grep "diagram_operation\|operation_rejected\|state_correction" | tail -50
```

### Full lifecycle of one operation

```bash
grep "OperationID.*<uuid>" logs/tmi.log | jq -c '{time, level, msg, operation_id, reason, applied}'
```

### Operation not broadcast, no feedback

Check for `operation_rejected` for that operation ID; if there is none, the server dropped it without telling the client.

```bash
grep "OperationID: <uuid>" logs/tmi.log | grep -E "REJECTED|operation_rejected"
```

### Client thinks an operation succeeded but the server doesn't have it

```bash
grep "VALIDATION FAILED" logs/tmi.log | tail -20
```

### Rejections by reason

```bash
jq 'select(.msg | contains("REJECTED")) | .reason' logs/tmi.log | sort | uniq -c
```
