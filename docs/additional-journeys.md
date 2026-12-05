# TMI additional journeys

Secondary journeys outside the critical set in `docs/journeys.md`, added for full API coverage per the ADR amendment (#1310). Each one covers operations that no critical journey owns. Their Arazzo workflows live in `api-schema/tmi-additional-journeys.arazzo.yaml`.

The JSON block at the end is the machine-readable source; the sections above render it.

Surface coverage: 16 operations covered by 3 journeys.

## Summary

| Rank | Journey | Actor | Depends on | Criticality |
| ---- | ------- | ----- | ---------- | ----------- |
| 18 | A1: Ask Timmy about a threat model | security reviewer | J6 | low |
| 19 | A2: Give feedback on content and usability | user | J1 | low |
| 20 | A3: Manage personal preferences | user | J1 | low |

## A1: Ask Timmy about a threat model

- **Actor:** security reviewer
- **Rank:** 18 (low)
- **Depends on:** J6
- **Entry point:** `POST /threat_models/{threat_model_id}/chat/sessions`

A security reviewer opens a Timmy chat session on a threat model, lists and reads it back, asks a question, reads the conversation history, refreshes the session's source snapshot after the threat model changed, and deletes the session. Messages to a deleted session return 404. Outcome: a transient chat session scoped to one threat model and one user.

Why it matters: Secondary assistant feature outside the critical set; added for coverage (#1310).

Operations: `createTimmyChatSession`, `listTimmyChatSessions`, `getTimmyChatSession`, `createTimmyChatMessage`, `listTimmyChatMessages`, `refreshTimmySources`, `deleteTimmyChatSession`

## A2: Give feedback on content and usability

- **Actor:** user
- **Rank:** 19 (low)
- **Depends on:** J1
- **Entry point:** `POST /threat_models/{threat_model_id}/feedback; POST /usability_feedback`

A user rates a note in a threat model with a thumbs-up and reads the feedback back; the same user rates a UI surface and an administrator reads the usability feedback. Both surfaces are append-only. Outcome: one content feedback row and one usability feedback row, each retrievable by id.

Why it matters: Telemetry-style feature outside the critical set; added for coverage (#1310).

Operations: `createContentFeedback`, `listContentFeedback`, `getContentFeedback`, `createUsabilityFeedback`, `listUsabilityFeedback`, `getUsabilityFeedback`

## A3: Manage personal preferences

- **Actor:** user
- **Rank:** 20 (low)
- **Depends on:** J1
- **Entry point:** `POST /me/preferences`

A user stores client preferences keyed by client name, reads them back, replaces them with a PUT, and reads them again. Creating preferences twice returns 409. Outcome: the stored preferences equal the last PUT body.

Why it matters: Small user-scoped resource outside the critical set; added for coverage (#1310).

Operations: `createCurrentUserPreferences`, `getCurrentUserPreferences`, `updateCurrentUserPreferences`

## Machine-readable journeys

```json
{
  "contract_version": "2.0.0",
  "candidates": [
    {
      "id": "A1",
      "name": "Ask Timmy about a threat model",
      "actor": "security reviewer",
      "narrative": "A security reviewer opens a Timmy chat session on a threat model, lists and reads it back, asks a question, reads the conversation history, refreshes the session's source snapshot after the threat model changed, and deletes the session. Messages to a deleted session return 404. Outcome: a transient chat session scoped to one threat model and one user.",
      "entry_point": "POST /threat_models/{threat_model_id}/chat/sessions",
      "evidence": [
        "wiki:Timmy-AI-Assistant.md:52",
        "api-schema/tmi-openapi.json:/threat_models/{threat_model_id}/chat/sessions"
      ],
      "business_criticality": "low",
      "rank": 18,
      "rationale": "Secondary assistant feature outside the critical set; added for coverage (#1310).",
      "depends_on": [
        "J6"
      ],
      "requirement_ids": [],
      "operations": [
        "createTimmyChatSession",
        "listTimmyChatSessions",
        "getTimmyChatSession",
        "createTimmyChatMessage",
        "listTimmyChatMessages",
        "refreshTimmySources",
        "deleteTimmyChatSession"
      ],
      "user_supplied": false
    },
    {
      "id": "A2",
      "name": "Give feedback on content and usability",
      "actor": "user",
      "narrative": "A user rates a note in a threat model with a thumbs-up and reads the feedback back; the same user rates a UI surface and an administrator reads the usability feedback. Both surfaces are append-only. Outcome: one content feedback row and one usability feedback row, each retrievable by id.",
      "entry_point": "POST /threat_models/{threat_model_id}/feedback; POST /usability_feedback",
      "evidence": [
        "wiki:Feedback-APIs.md:5",
        "wiki:Feedback-APIs.md:15",
        "api-schema/tmi-openapi.json:/usability_feedback"
      ],
      "business_criticality": "low",
      "rank": 19,
      "rationale": "Telemetry-style feature outside the critical set; added for coverage (#1310).",
      "depends_on": [
        "J1"
      ],
      "requirement_ids": [],
      "operations": [
        "createContentFeedback",
        "listContentFeedback",
        "getContentFeedback",
        "createUsabilityFeedback",
        "listUsabilityFeedback",
        "getUsabilityFeedback"
      ],
      "user_supplied": false
    },
    {
      "id": "A3",
      "name": "Manage personal preferences",
      "actor": "user",
      "narrative": "A user stores client preferences keyed by client name, reads them back, replaces them with a PUT, and reads them again. Creating preferences twice returns 409. Outcome: the stored preferences equal the last PUT body.",
      "entry_point": "POST /me/preferences",
      "evidence": [
        "api-schema/tmi-openapi.json:/me/preferences"
      ],
      "business_criticality": "low",
      "rank": 20,
      "rationale": "Small user-scoped resource outside the critical set; added for coverage (#1310).",
      "depends_on": [
        "J1"
      ],
      "requirement_ids": [],
      "operations": [
        "createCurrentUserPreferences",
        "getCurrentUserPreferences",
        "updateCurrentUserPreferences"
      ],
      "user_supplied": false
    }
  ],
  "surface_coverage": "16 operations covered by 3 journeys"
}
```
