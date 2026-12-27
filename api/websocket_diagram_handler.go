package api

import (
	"encoding/json"
	"runtime/debug"
	"time"

	"github.com/ericfitz/tmi/internal/slogging"
	"github.com/google/uuid"
)

// DiagramOperationRequestHandler handles diagram operation request messages
type DiagramOperationRequestHandler struct{}

// MessageType returns the message type this handler processes
func (h *DiagramOperationRequestHandler) MessageType() string {
	return "diagram_operation_request"
}

// HandleMessage processes diagram operation request messages
func (h *DiagramOperationRequestHandler) HandleMessage(session *DiagramSession, client *WebSocketClient, message []byte) error {
	defer func() {
		if r := recover(); r != nil {
			slogging.Get().Error("PANIC in DiagramOperationRequestHandler - Session: %s, User: %s, Error: %v, Stack: %s",
				session.ID, client.UserID, r, debug.Stack())
		}
	}()

	startTime := time.Now()
	slogging.Get().Debug("[TRACE-BROADCAST] DiagramOperationRequestHandler.HandleMessage ENTRY - Session: %s, User: %s, Client pointer: %p, Message size: %d bytes",
		session.ID, client.UserID, client, len(message))

	// Check permission before processing diagram operations
	// Users must have writer or owner role on the threat model to modify diagrams
	if !session.checkMutationPermission(client) {
		slogging.Get().Warn("Diagram operation denied - insufficient permissions - Session: %s, User: %s",
			session.ID, client.UserID)
		session.sendAuthorizationDenied(client, "", "insufficient_permissions")
		return nil
	}

	var req DiagramOperationRequest
	if err := json.Unmarshal(message, &req); err != nil {
		slogging.Get().Error("Failed to parse diagram operation request - Session: %s, User: %s, Error: %v",
			session.ID, client.UserID, err)
		return err
	}

	// Refused before it is echoed or logged: it is not a UUID, so it could be anything.
	if !isValidUUIDString(req.OperationID) {
		slogging.Get().Warn("Diagram operation REJECTED - Session: %s, User: %s, operation_id is not a UUID", session.ID, client.UserID)
		session.sendOperationRejected(client, uuid.Nil.String(), nil, wsReasonValidationFailed,
			"operation_id must be a UUID", nil, true)
		return nil
	}

	slogging.Get().Debug("[TRACE-BROADCAST] Parsed diagram operation request - Session: %s, User: %s, OperationID: %s, OperationType: %s, CellCount: %d",
		session.ID, client.UserID, req.OperationID, req.Operation.Type, len(req.Operation.Cells))

	// Log details of each cell operation in the message
	for i, cellOp := range req.Operation.Cells {
		slogging.Get().Debug("[TRACE-BROADCAST] Cell operation %d - CellID: %s, Operation: '%s', HasData: %v",
			i, cellOp.ID, cellOp.Operation, cellOp.Data != nil)
	}

	// Use authenticated client context for initiating_user (client cannot spoof identity)

	// Assign sequence number for operation tracking
	session.mu.Lock()
	sequenceNumber := session.NextSequenceNumber
	session.NextSequenceNumber++
	session.mu.Unlock()

	req.SequenceNumber = &sequenceNumber

	slogging.Get().Debug("Assigned sequence number - Session: %s, User: %s, OperationID: %s, SequenceNumber: %d",
		session.ID, client.UserID, req.OperationID, sequenceNumber)

	applied, err := session.Hub.ApplyDiagramOperation(session.DiagramID, req.Operation)
	if err != nil {
		rejection := operationRejection(session.DiagramID, err)
		requiresResync := rejection.Reason != wsReasonNoStateChange
		slogging.Get().Warn("Diagram operation REJECTED - Session: %s, User: %s, OperationID: %s, Reason: %s, RequiresResync: %v, AffectedCells: %v, Message: %s",
			session.ID, client.UserID, req.OperationID, rejection.Reason, requiresResync, rejection.CellIDs,
			slogging.SanitizeLogMessage(rejection.Message))
		session.sendOperationRejected(client, req.OperationID, req.SequenceNumber, rejection.Reason,
			rejection.Message, rejection.CellIDs, requiresResync)
		return nil
	}

	event := DiagramOperationEvent{
		MessageType:    MessageTypeDiagramOperationEvent,
		InitiatingUser: client.toUser(),
		OperationID:    req.OperationID,
		SequenceNumber: req.SequenceNumber,
		UpdateVector:   applied.UpdateVector,
		Operation:      applied.Operation,
	}
	session.addToHistory(event, client.UserID, applied.PreviousState)
	session.broadcastToOthers(client, event)

	slogging.Get().Debug("Completed diagram operation processing - Session: %s, User: %s, Duration: %v",
		session.ID, client.UserID, time.Since(startTime))

	return nil
}
