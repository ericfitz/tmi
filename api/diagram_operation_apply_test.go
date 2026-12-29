package api

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// liveFixture is a two-client session over a SQLite-backed diagram, which
// refuses malformed cells as the production store does.
type liveFixture struct {
	session       *DiagramSession
	sender, other *WebSocketClient
}

func newLiveFixture(t *testing.T) *liveFixture {
	t.Helper()
	_, ds, _, tmID := setupStampedStores(t)
	orig := DiagramStore
	t.Cleanup(func() { DiagramStore = orig })
	DiagramStore = ds

	session, sender := createTestSession(t, "")
	session.Hub = NewWebSocketHubForTests()
	session.DiagramID = createStampedDiagram(t, ds, tmID).Id.String()
	other := addClientToSession(t, session, testAliceProviderID, "alice@example.com", "Alice", "test-idp")
	return &liveFixture{session: session, sender: sender, other: other}
}

func (f *liveFixture) send(t *testing.T, client *WebSocketClient, cellOps ...string) {
	t.Helper()
	msg := `{"message_type":"diagram_operation_request","operation_id":"` + uuid.NewString() +
		`","operation":{"type":"patch","cells":[` + strings.Join(cellOps, ",") + `]}}`
	assert.NoError(t, (&DiagramOperationRequestHandler{}).HandleMessage(f.session, client, []byte(msg)))
}

func (f *liveFixture) stored(t *testing.T) DfdDiagram {
	t.Helper()
	d, err := DiagramStore.Get(f.session.DiagramID)
	require.NoError(t, err)
	return d
}

func cellOpJSON(operation, id, data string) string {
	if data == "" {
		return `{"id":"` + id + `","operation":"` + operation + `"}`
	}
	return `{"id":"` + id + `","operation":"` + operation + `","data":` + data + `}`
}

// received decodes the next message queued for a client.
func received[T any](t *testing.T, client *WebSocketClient) T {
	t.Helper()
	var out T
	msgs := drainChannel(client.Send)
	require.Len(t, msgs, 1)
	require.NoError(t, json.Unmarshal(msgs[0], &out))
	return out
}

func TestDiagramOperation_RejectionReachesOnlySenderAndStoresNothing(t *testing.T) {
	for name, ops := range map[string][]string{
		"unknown member": {cellOpJSON("add", vNodeA, strings.Replace(flatNodeA, `"x":1`, `"x":1,"bogus":1`, 1))},
		"second operation invalid": {
			cellOpJSON("add", vNodeA, flatNodeA),
			cellOpJSON("add", vNodeB, strings.Replace(flatNodeB, `"x":200`, `"x":200,"bogus":1`, 1)),
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLiveFixture(t)
			before := f.stored(t)

			f.send(t, f.sender, ops...)

			rejected := received[OperationRejectedMessage](t, f.sender)
			assert.Equal(t, MessageTypeOperationRejected, rejected.MessageType)
			assert.Equal(t, "validation_failed", rejected.Reason)
			assert.True(t, rejected.RequiresResync)
			assert.Empty(t, drainChannel(f.other.Send))
			assert.Equal(t, before, f.stored(t))
		})
	}
}

func TestDiagramOperation_AcceptedRaisesVectorOnceAndBroadcastsCleanedData(t *testing.T) {
	f := newLiveFixture(t)
	before := *f.stored(t).UpdateVector
	nodeA := strings.Replace(flatNodeA, `"x":1`, `"x":1,"data":{"_metadata":[{"key":"k","value":"<b>v</b>"}]}`, 1)

	f.send(t, f.sender, cellOpJSON("add", vNodeA, nodeA), cellOpJSON("add", vNodeB, flatNodeB))

	after := f.stored(t)
	require.Len(t, after.Cells, 2)
	assert.Equal(t, before+1, *after.UpdateVector)
	event := received[DiagramOperationEvent](t, f.other)
	assert.Equal(t, before+1, event.UpdateVector)
	require.Len(t, event.Operation.Cells, 2)
	node, err := event.Operation.Cells[0].Data.AsNode()
	require.NoError(t, err)
	assert.Equal(t, "v", (*node.Data.UnderscoreMetadata)[0].Value)
}

func TestDiagramOperation_CombiningMarkAfterNewlineBroadcastsAndStores(t *testing.T) {
	f := newLiveFixture(t)
	nodeA := strings.Replace(flatNodeA, `"x":1`, `"x":1,"attrs":{"text":{"text":"a\n`+"\u0303cafe\u0301"+`"}}`, 1)

	f.send(t, f.sender, cellOpJSON("add", vNodeA, nodeA))

	after := f.stored(t)
	require.Len(t, after.Cells, 1)
	storedNode, err := after.Cells[0].AsNode()
	require.NoError(t, err)
	require.NotNil(t, storedNode.Attrs)
	require.NotNil(t, storedNode.Attrs.Text)
	require.NotNil(t, storedNode.Attrs.Text.Text)
	assert.Equal(t, "a\n\u0303caf\u00e9", *storedNode.Attrs.Text.Text)

	event := received[DiagramOperationEvent](t, f.other)
	require.Len(t, event.Operation.Cells, 1)
	broadcastNode, err := event.Operation.Cells[0].Data.AsNode()
	require.NoError(t, err)
	assert.Equal(t, "a\n\u0303caf\u00e9", *broadcastNode.Attrs.Text.Text)
}

func TestDiagramOperation_ConcurrentEditsAreBothStored(t *testing.T) {
	f := newLiveFixture(t)

	var wg sync.WaitGroup
	wg.Go(func() { f.send(t, f.sender, cellOpJSON("add", vNodeA, flatNodeA)) })
	wg.Go(func() { f.send(t, f.other, cellOpJSON("add", vNodeB, flatNodeB)) })
	wg.Wait()

	assert.Len(t, f.stored(t).Cells, 2)
}

func TestDiagramOperation_RedoThatNoLongerAppliesAsksForResync(t *testing.T) {
	f := newLiveFixture(t)
	f.send(t, f.sender, cellOpJSON("add", vNodeA, flatNodeA))
	f.session.processUndoRequest(f.sender, []byte(`{}`))
	require.Empty(t, f.stored(t).Cells)
	// The cell the redo would add is back by another route.
	_, err := f.session.Hub.UpdateDiagramCells(f.session.DiagramID, diagramCells(t, "["+flatNodeA+"]"), "websocket", "")
	require.NoError(t, err)
	drainChannel(f.sender.Send)
	drainChannel(f.other.Send)
	before := f.stored(t)

	f.session.processRedoRequest(f.sender, []byte(`{}`))

	assert.Equal(t, "resync_required", received[HistoryOperationMessage](t, f.sender).Message)
	assert.Empty(t, drainChannel(f.other.Send))
	assert.Equal(t, before, f.stored(t))
}

// patchOp decodes cell operations as the WebSocket handler does.
func patchOp(t *testing.T, opType string, cellOps ...string) CellPatchOperation {
	t.Helper()
	var op CellPatchOperation
	require.NoError(t, json.Unmarshal([]byte(`{"type":"`+opType+`","cells":[`+strings.Join(cellOps, ",")+`]}`), &op))
	return op
}

// applyCellOperations applies a live edit to a copy of cells, all or nothing.
// It returns the new cells and the cleaned operation, or a
// *cellOperationRejection. It never modifies its arguments.
func applyCellOperations(cells []DfdDiagram_Cells_Item, op CellPatchOperation) ([]DfdDiagram_Cells_Item, CellPatchOperation, error) {
	cleaned, err := cleanCellOperations(op)
	if err != nil {
		return nil, CellPatchOperation{}, err
	}
	out, err := applyCleanedOperations(cells, cleaned)
	if err != nil {
		return nil, CellPatchOperation{}, err
	}
	return out, cleaned, nil
}

func TestApplyCellOperations_Rejections(t *testing.T) {
	with := func(member string) string { return strings.Replace(flatNodeA, `"x":1`, `"x":1,`+member, 1) }
	label := func(text string) string { return with(`"attrs":{"text":{"text":"` + text + `"}}`) }
	addA := func(data string) string { return cellOpJSON("add", vNodeA, data) }

	for name, tc := range map[string]struct {
		cells, opType, reason string
		ops                   []string
	}{
		"type is not patch":        {`[]`, "replace", "invalid_operation_type", []string{addA(flatNodeA)}},
		"no cell operations":       {`[]`, "patch", "empty_operation", nil},
		"unknown operation":        {`[]`, "patch", "validation_failed", []string{cellOpJSON("move", vNodeA, flatNodeA)}},
		"ID is not a UUID":         {`[]`, "patch", "validation_failed", []string{cellOpJSON("remove", "secret-value", "")}},
		"add without data":         {`[]`, "patch", "validation_failed", []string{addA("")}},
		"update without data":      {validCells, "patch", "validation_failed", []string{cellOpJSON("update", vNodeA, "")}},
		"schema violation":         {`[]`, "patch", "validation_failed", []string{addA(with(`"angle":"secret-value"`))}},
		"unknown member":           {`[]`, "patch", "validation_failed", []string{addA(with(`"bogus":1,"data":{"_metadata":[{"key":"k","value":"v"}]}`))}},
		"data ID differs":          {`[]`, "patch", "validation_failed", []string{addA(flatNodeB)}},
		"metadata refused":         {`[]`, "patch", "validation_failed", []string{addA(with(`"data":{"_metadata":[{"key":"k","value":"{{secret-value}}"}]}`))}},
		"zero-width literal":       {`[]`, "patch", "validation_failed", []string{addA(label("secret-value\u200b"))}},
		"zero-width escape":        {`[]`, "patch", "validation_failed", []string{addA(label(`secret-value\u200b`))}},
		"repeated member":          {`[]`, "patch", "validation_failed", []string{addA(repeatedNode)}},
		"invalid UTF-8":            {`[]`, "patch", "validation_failed", []string{addA(label("secret-value\xff"))}},
		"zero-width as entity":     {`[]`, "patch", "validation_failed", []string{addA(with(`"data":{"_metadata":[{"key":"k","value":"secret-value&#8203;x"}]}`))}},
		"bidi override as entity":  {`[]`, "patch", "validation_failed", []string{addA(with(`"data":{"_metadata":[{"key":"k","value":"secret-value&#x202E;x"}]}`))}},
		"add of an existing cell":  {validCells, "patch", "conflict_detected", []string{addA(flatNodeA)}},
		"update of a missing cell": {`[]`, "patch", "conflict_detected", []string{cellOpJSON("update", vNodeA, flatNodeA)}},
		"structural rule":          {validCells, "patch", "validation_failed", []string{cellOpJSON("remove", vNodeA, "")}},
		"only removes missing":     {`[]`, "patch", "no_state_change", []string{cellOpJSON("remove", vNodeA, "")}},
	} {
		t.Run(name, func(t *testing.T) {
			cells := diagramCells(t, tc.cells)
			op := patchOp(t, tc.opType, tc.ops...)
			before, err := json.Marshal([]any{cells, op})
			require.NoError(t, err)

			_, _, err = applyCellOperations(cells, op)

			var rejection *cellOperationRejection
			require.ErrorAs(t, err, &rejection)
			assert.Equal(t, tc.reason, rejection.Reason)
			assert.NotContains(t, rejection.Message, "secret-value")
			assert.NotContains(t, rejection.CellIDs, "secret-value")
			after, err := json.Marshal([]any{cells, op})
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after), "inputs must be unchanged")
		})
	}
}

func TestApplyCellOperations_Accepts(t *testing.T) {
	child := strings.Replace(flatNodeB, `"x":200`, `"x":200,"parent":"`+vNodeA+`"`, 1)
	orphaned := cellOpJSON("update", vNodeB, flatNodeB)

	for name, ops := range map[string][]string{
		"node deleted first": {cellOpJSON("remove", vNodeA, ""), cellOpJSON("remove", vEdge, ""), orphaned},
		"node deleted last":  {orphaned, cellOpJSON("remove", vEdge, ""), cellOpJSON("remove", vNodeA, "")},
	} {
		t.Run(name, func(t *testing.T) {
			cells := diagramCells(t, `[`+flatNodeA+`,`+child+`,`+edgeAB+`]`)
			got, _, err := applyCellOperations(cells, patchOp(t, "patch", ops...))
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, vNodeB, extractCellID(&got[0]))
			assert.Len(t, cells, 3)
		})
	}

	t.Run("remove of a missing cell with a real change", func(t *testing.T) {
		got, _, err := applyCellOperations(nil, patchOp(t, "patch",
			cellOpJSON("remove", vNodeB, ""), cellOpJSON("add", vNodeA, flatNodeA)))
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, vNodeA, extractCellID(&got[0]))
	})

	t.Run("add then update of one cell", func(t *testing.T) {
		moved := strings.Replace(flatNodeA, `"x":1`, `"x":9`, 1)
		got, _, err := applyCellOperations(nil, patchOp(t, "patch",
			cellOpJSON("add", vNodeA, flatNodeA), cellOpJSON("update", vNodeA, moved)))
		require.NoError(t, err)
		require.Len(t, got, 1)
		node, err := got[0].AsNode()
		require.NoError(t, err)
		assert.Equal(t, float32(9), node.Position.X)
	})

	t.Run("remove drops its data", func(t *testing.T) {
		got, cleaned, err := applyCellOperations(diagramCells(t, `[`+flatNodeA+`]`),
			patchOp(t, "patch", cellOpJSON("remove", vNodeA, flatNodeB)))
		require.NoError(t, err)
		assert.Empty(t, got)
		require.Len(t, cleaned.Cells, 1)
		assert.Nil(t, cleaned.Cells[0].Data)
	})

	t.Run("upper-case IDs are the same cell", func(t *testing.T) {
		const lower = "abcdefab-cdef-4abc-8def-abcdefabcdef"
		node := strings.Replace(flatNodeA, vNodeA, lower, 1)
		upper := strings.ToUpper(lower)
		got, cleaned, err := applyCellOperations(diagramCells(t, `[`+node+`]`),
			patchOp(t, "patch", cellOpJSON("update", upper, strings.Replace(node, lower, upper, 1))))
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, lower, cleaned.Cells[0].ID)
	})

	t.Run("text is normalized to NFC", func(t *testing.T) {
		decomposed := strings.Replace(flatNodeA, `"x":1`, "\"x\":1,\"attrs\":{\"text\":{\"text\":\"e\u0301\"}}", 1)
		got, _, err := applyCellOperations(nil, patchOp(t, "patch", cellOpJSON("add", vNodeA, decomposed)))
		require.NoError(t, err)
		raw, err := got[0].MarshalJSON()
		require.NoError(t, err)
		assert.Contains(t, string(raw), "\u00e9")
	})

	t.Run("combining mark after JSON escape in cell label is preserved and NFC-normalized", func(t *testing.T) {
		cases := []struct {
			name    string
			rawText string
			want    string
		}{
			{
				name:    "newline followed by combining tilde",
				rawText: `a\n` + "\u0303" + `b`,
				want:    "a\n\u0303b",
			},
			{
				name:    "newline followed by combining tilde and NFD accent",
				rawText: `a\n` + "\u0303e\u0301b",
				want:    "a\n\u0303\u00e9b",
			},
			{
				name:    "escaped n followed by literal combining tilde",
				rawText: `a\u006e` + "\u0303" + `b`,
				want:    "a\u00f1b",
			},
			{
				name:    "escaped combining acute",
				rawText: `e\u0301`,
				want:    "\u00e9",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				nodeJSON := strings.Replace(flatNodeA, `"x":1`, `"x":1,"attrs":{"text":{"text":"`+tc.rawText+`"}}`, 1)
				got, _, err := applyCellOperations(nil, patchOp(t, "patch", cellOpJSON("add", vNodeA, nodeJSON)))
				require.NoError(t, err)
				require.Len(t, got, 1)
				node, err := got[0].AsNode()
				require.NoError(t, err)
				require.NotNil(t, node.Attrs)
				require.NotNil(t, node.Attrs.Text)
				require.NotNil(t, node.Attrs.Text.Text)
				assert.Equal(t, tc.want, *node.Attrs.Text.Text)
			})
		}
	})
}

// Validate must accept every reason the server sends.
func TestOperationRejectedMessage_AcceptsSaveFailed(t *testing.T) {
	msg := OperationRejectedMessage{MessageType: MessageTypeOperationRejected, OperationID: uuid.NewString(),
		Reason: wsReasonSaveFailed, Message: "m"}
	require.NoError(t, msg.Validate())
}

func TestDiagramOperation_RefusesOperationIDThatIsNotAUUID(t *testing.T) {
	f := newLiveFixture(t)
	before := f.stored(t)
	msg := `{"message_type":"diagram_operation_request","operation_id":"secret-value","operation":{"type":"patch","cells":[` +
		cellOpJSON("add", vNodeA, flatNodeA) + `]}}`

	require.NoError(t, (&DiagramOperationRequestHandler{}).HandleMessage(f.session, f.sender, []byte(msg)))

	msgs := drainChannel(f.sender.Send)
	require.Len(t, msgs, 1)
	assert.Contains(t, string(msgs[0]), `"reason":"validation_failed"`)
	assert.NotContains(t, string(msgs[0]), "secret-value")
	assert.Empty(t, drainChannel(f.other.Send))
	assert.Equal(t, before, f.stored(t))
}

func TestProcessPresenterSelection_DropsInvalidMessage(t *testing.T) {
	session, host := createTestSession(t, "")
	other := addClientToSession(t, session, testAliceProviderID, "alice@example.com", "Alice", "test-idp")

	session.processPresenterSelection(host, []byte(`{"message_type":"presenter_selection","selected_cells":["secret-value"]}`))

	assert.Empty(t, drainChannel(other.Send))
}
