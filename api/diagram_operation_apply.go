package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/ericfitz/tmi/internal/slogging"
	"golang.org/x/text/unicode/norm"
)

// cellOperationRejection says why a live edit was refused. Message names cells
// and rules, never a submitted value; CellIDs holds only well-formed IDs.
type cellOperationRejection struct {
	Reason  string
	Message string
	CellIDs []string
}

func (r *cellOperationRejection) Error() string { return r.Reason + ": " + r.Message }

// cleanCellOperation checks one cell operation and returns the form that is
// applied, stored and broadcast. It does not modify its input.
func cleanCellOperation(op CellOperation) (CellOperation, error) {
	op.ID = strings.ToLower(op.ID)
	if op.Operation == string(Remove) {
		op.Data = nil
	}
	if err := op.Validate(); err != nil {
		return op, err
	}
	if op.Data == nil {
		return op, nil
	}

	raw, err := op.Data.MarshalJSON()
	if err != nil {
		return op, errors.New("cell cannot be serialized")
	}
	// NFC as REST bodies get; validateCellSchema runs the character check.
	var data DfdDiagram_Cells_Item
	if err := data.UnmarshalJSON([]byte(norm.NFC.String(string(raw)))); err != nil {
		return op, errors.New("cell cannot be decoded")
	}
	// The schema judges the data as received, before anything re-encodes it.
	if err := validateCellSchema(data); err != nil {
		return op, err
	}
	cells := []DfdDiagram_Cells_Item{data}
	if err := SanitizeDiagramCellMetadata(cells); err != nil {
		return op, err
	}
	op.Data = &cells[0]
	return op, nil
}

// cleanCellOperations checks and cleans a whole message. It needs no diagram
// state, so it can run before the hub lock is taken. It returns a
// *cellOperationRejection on refusal and never modifies its argument.
func cleanCellOperations(op CellPatchOperation) (CellPatchOperation, error) {
	reject := func(reason, message string, cellIDs ...string) (CellPatchOperation, error) {
		return CellPatchOperation{}, &cellOperationRejection{Reason: reason, Message: message, CellIDs: cellIDs}
	}
	if op.Type != cellOperationTypePatch {
		return reject(wsReasonInvalidOperationType, "Operation type must be 'patch'")
	}
	if len(op.Cells) == 0 {
		return reject(wsReasonEmptyOperation, "Operation contains no cell operations")
	}
	cleaned := CellPatchOperation{Type: op.Type, Cells: make([]CellOperation, 0, len(op.Cells))}
	for n, received := range op.Cells {
		cellOp, err := cleanCellOperation(received)
		if err != nil {
			name, affected := fmt.Sprintf("#%d", n), []string(nil)
			if isValidUUIDString(cellOp.ID) {
				name, affected = cellOp.ID, []string{cellOp.ID}
			}
			return reject(wsReasonValidationFailed, fmt.Sprintf("cell %s: %v", name, err), affected...)
		}
		cleaned.Cells = append(cleaned.Cells, cellOp)
	}
	return cleaned, nil
}

// applyCleanedOperations applies the result of cleanCellOperations to a copy of
// cells and checks the structural rules.
func applyCleanedOperations(cells []DfdDiagram_Cells_Item, cleaned CellPatchOperation) ([]DfdDiagram_Cells_Item, error) {
	reject := func(reason, message string, cellIDs ...string) ([]DfdDiagram_Cells_Item, error) {
		return nil, &cellOperationRejection{Reason: reason, Message: message, CellIDs: cellIDs}
	}

	out := slices.Clone(cells)
	index := make(map[string]int, len(out)) // cell ID -> position in out
	for i := range out {
		index[extractCellID(&out[i])] = i
	}
	removed := make(map[int]bool)
	ids := make([]string, 0, len(cleaned.Cells))
	changed := false

	for _, cellOp := range cleaned.Cells {
		ids = append(ids, cellOp.ID)

		i, exists := index[cellOp.ID]
		switch cellOp.Operation {
		case string(Add):
			if exists {
				return reject(wsReasonConflictDetected, fmt.Sprintf("cell %s: already exists", cellOp.ID), cellOp.ID)
			}
			index[cellOp.ID] = len(out)
			out = append(out, *cellOp.Data)
		case cellOperationTypeUpdate:
			if !exists {
				return reject(wsReasonConflictDetected, fmt.Sprintf("cell %s: does not exist", cellOp.ID), cellOp.ID)
			}
			out[i] = *cellOp.Data
		case string(Remove):
			if !exists {
				continue
			}
			removed[i] = true
			delete(index, cellOp.ID)
		}
		changed = true
	}
	if !changed {
		return reject(wsReasonNoStateChange, "Operation resulted in no state changes")
	}

	kept := out[:0]
	for i := range out {
		if !removed[i] {
			kept = append(kept, out[i])
		}
	}
	if err := validateCellStructure(kept); err != nil {
		return reject(wsReasonValidationFailed, err.Error(), ids...)
	}
	return kept, nil
}

// appliedOperation is a live edit as it was stored.
type appliedOperation struct {
	Operation     CellPatchOperation
	PreviousState map[string]*DfdDiagram_Cells_Item
	UpdateVector  int64
}

// ApplyDiagramOperation applies a live edit and saves it once. Reading,
// checking and saving share the hub's update lock, so concurrent edits do not
// overwrite each other. A refused edit changes nothing; operationRejection says
// why.
func (h *WebSocketHub) ApplyDiagramOperation(diagramID string, op CellPatchOperation) (*appliedOperation, error) {
	// Cleaning needs no diagram state: keep it outside the lock all diagrams share.
	cleaned, err := cleanCellOperations(op)
	if err != nil {
		return nil, err
	}
	applied := &appliedOperation{Operation: cleaned}
	result, err := h.UpdateDiagram(diagramID, func(diagram DfdDiagram) (DfdDiagram, bool, error) {
		cells, err := applyCleanedOperations(diagram.Cells, cleaned)
		if err != nil {
			return diagram, false, err
		}
		// The old slice is replaced below, never written to.
		applied.PreviousState = buildCellState(diagram.Cells)
		diagram.Cells = cells
		return diagram, true, nil
	}, "websocket", "", nil)
	if err != nil {
		return nil, err
	}
	applied.UpdateVector = result.NewVector
	return applied, nil
}

// operationRejection turns any failure to apply a live edit into the reason the
// client is given.
func operationRejection(diagramID string, err error) *cellOperationRejection {
	var rejection *cellOperationRejection
	if errors.As(err, &rejection) {
		return rejection
	}
	var reqErr *RequestError
	if errors.As(err, &reqErr) && reqErr.Status == http.StatusBadRequest {
		return &cellOperationRejection{Reason: wsReasonValidationFailed, Message: reqErr.Message}
	}
	if errors.Is(err, ErrDiagramNotFound) {
		return &cellOperationRejection{Reason: wsReasonDiagramNotFound, Message: "Target diagram could not be retrieved"}
	}
	slogging.Get().Error("Failed to save diagram %s after operation: %v", diagramID, err)
	return &cellOperationRejection{Reason: wsReasonSaveFailed, Message: "Failed to persist diagram changes"}
}
