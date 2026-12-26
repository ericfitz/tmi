package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nodeJSONWithPortLabel(nodeID string, portItem map[string]any) string {
	node := map[string]any{
		"id":     nodeID,
		"shape":  "process",
		"x":      100,
		"y":      120,
		"width":  140,
		"height": 80,
		"data": map[string]any{
			"_metadata": []any{},
		},
		"ports": map[string]any{
			"groups": map[string]any{
				"top": map[string]any{
					"position": "top",
				},
			},
			"items": []any{portItem},
		},
	}
	b, err := json.Marshal(node)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func setupDiagramRouterWithOpenAPIValidation(t *testing.T) *gin.Engine {
	t.Helper()
	InitTestFixtures()
	gin.SetMode(gin.TestMode)
	validator, err := SetupOpenAPIValidation()
	require.NoError(t, err)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("userEmail", TestFixtures.OwnerUser)
		c.Set("userID", TestFixtures.OwnerUser)
		c.Set("userProvider", "test")
		c.Set("userIdP", "test")
		c.Next()
	})
	r.Use(ThreatModelMiddleware())
	r.Use(validator)

	tmHandler := NewThreatModelHandler(NewWebSocketHubForTests())
	r.POST("/threat_models", tmHandler.CreateThreatModel)

	handler := NewThreatModelDiagramHandler(NewWebSocketHubForTests())
	r.POST("/threat_models/:threat_model_id/diagrams", func(c *gin.Context) {
		handler.CreateDiagram(c, c.Param("threat_model_id"))
	})
	r.GET("/threat_models/:threat_model_id/diagrams/:diagram_id", func(c *gin.Context) {
		handler.GetDiagramByID(c, c.Param("threat_model_id"), c.Param("diagram_id"))
	})
	r.PUT("/threat_models/:threat_model_id/diagrams/:diagram_id", func(c *gin.Context) {
		handler.UpdateDiagram(c, c.Param("threat_model_id"), c.Param("diagram_id"))
	})
	r.PATCH("/threat_models/:threat_model_id/diagrams/:diagram_id", func(c *gin.Context) {
		handler.PatchDiagram(c, c.Param("threat_model_id"), c.Param("diagram_id"))
	})
	return r
}

func assertPortLabelInGetResponse(t *testing.T, body []byte, wantText, wantPosition string) {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(body, &doc))
	cells, ok := doc["cells"].([]any)
	require.True(t, ok, "GET response must contain cells array: %s", string(body))
	require.Len(t, cells, 1)
	cell, ok := cells[0].(map[string]any)
	require.True(t, ok)
	ports, ok := cell["ports"].(map[string]any)
	require.True(t, ok, "node must contain ports: %s", string(body))
	items, ok := ports["items"].([]any)
	require.True(t, ok)
	require.Len(t, items, 1)
	item, ok := items[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "top", item["id"])
	assert.Equal(t, "top", item["group"])

	label, ok := item["label"].(map[string]any)
	require.True(t, ok, "port item must preserve label on GET, got item=%v", item)
	assert.Equal(t, wantText, label["text"])
	if wantPosition != "" {
		pos, ok := label["position"].(map[string]any)
		require.True(t, ok, "port label must preserve position on GET, got label=%v", label)
		assert.Equal(t, wantPosition, pos["name"])
	} else {
		_, hasPos := label["position"]
		assert.False(t, hasPos, "position should be omitted when not set")
	}
}

func createValidTestThreatModelWithDiagram(t *testing.T, router *gin.Engine, tmName, diagName string) (ThreatModel, DfdDiagram) {
	t.Helper()
	tmReqBody, err := json.Marshal(map[string]any{
		"name":        tmName,
		"description": "test",
	})
	require.NoError(t, err)

	tmReq := httptest.NewRequest(http.MethodPost, "/threat_models", bytes.NewReader(tmReqBody))
	tmReq.Header.Set("Content-Type", "application/json")
	tmW := httptest.NewRecorder()
	router.ServeHTTP(tmW, tmReq)
	require.Equal(t, http.StatusCreated, tmW.Code, tmW.Body.String())

	var tm ThreatModel
	require.NoError(t, json.Unmarshal(tmW.Body.Bytes(), &tm))
	require.NotNil(t, tm.Id)

	diagReqBody, err := json.Marshal(map[string]any{
		"name": diagName,
		"type": "DFD-1.0.0",
	})
	require.NoError(t, err)

	diagReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/threat_models/%s/diagrams", tm.Id.String()), bytes.NewReader(diagReqBody))
	diagReq.Header.Set("Content-Type", "application/json")
	diagW := httptest.NewRecorder()
	router.ServeHTTP(diagW, diagReq)
	require.Equal(t, http.StatusCreated, diagW.Code, diagW.Body.String())

	var diagram DfdDiagram
	require.NoError(t, json.Unmarshal(diagW.Body.Bytes(), &diagram))
	require.NotNil(t, diagram.Id)
	return tm, diagram
}

func TestPortLabel_RoundTripViaPatchPutAndCollab(t *testing.T) {
	t.Run("PATCH replace /cells preserves port label on next GET", func(t *testing.T) {
		r := setupDiagramRouterWithOpenAPIValidation(t)
		tm, diag := createValidTestThreatModelWithDiagram(t, r, "Port Label TM", "Port Label Diagram")
		diagURL := fmt.Sprintf("/threat_models/%s/diagrams/%s", tm.Id.String(), diag.Id.String())

		nodeID := uuid.New().String()
		cellRaw := json.RawMessage(nodeJSONWithPortLabel(nodeID, map[string]any{
			"id":    "top",
			"group": "top",
			"label": map[string]any{
				"text":     "HTTPS",
				"position": map[string]any{"name": "outside"},
			},
		}))
		patchBody, err := json.Marshal([]map[string]any{
			{"op": "replace", "path": "/cells", "value": []json.RawMessage{cellRaw}},
		})
		require.NoError(t, err)

		patchReq := httptest.NewRequest(http.MethodPatch, diagURL, bytes.NewReader(patchBody))
		patchReq.Header.Set("Content-Type", "application/json-patch+json")
		patchW := httptest.NewRecorder()
		r.ServeHTTP(patchW, patchReq)
		require.Equal(t, http.StatusOK, patchW.Code, patchW.Body.String())

		getReq := httptest.NewRequest(http.MethodGet, diagURL, nil)
		getW := httptest.NewRecorder()
		r.ServeHTTP(getW, getReq)
		require.Equal(t, http.StatusOK, getW.Code, getW.Body.String())
		assertPortLabelInGetResponse(t, getW.Body.Bytes(), "HTTPS", "outside")

		// Changing only the port label on a subsequent PATCH must be detected and persist.
		cellRaw2 := json.RawMessage(nodeJSONWithPortLabel(nodeID, map[string]any{
			"id":    "top",
			"group": "top",
			"label": map[string]any{
				"text":     "gRPC",
				"position": map[string]any{"name": "inside"},
			},
		}))
		patchBody2, err := json.Marshal([]map[string]any{
			{"op": "replace", "path": "/cells", "value": []json.RawMessage{cellRaw2}},
		})
		require.NoError(t, err)

		patchReq2 := httptest.NewRequest(http.MethodPatch, diagURL, bytes.NewReader(patchBody2))
		patchReq2.Header.Set("Content-Type", "application/json-patch+json")
		patchW2 := httptest.NewRecorder()
		r.ServeHTTP(patchW2, patchReq2)
		require.Equal(t, http.StatusOK, patchW2.Code, patchW2.Body.String())

		var firstDiag, secondDiag DfdDiagram
		require.NoError(t, json.Unmarshal(patchW.Body.Bytes(), &firstDiag))
		require.NoError(t, json.Unmarshal(patchW2.Body.Bytes(), &secondDiag))
		require.NotNil(t, firstDiag.UpdateVector)
		require.NotNil(t, secondDiag.UpdateVector)
		assert.Greater(t, *secondDiag.UpdateVector, *firstDiag.UpdateVector, "updating port label must advance update_vector")

		getW2 := httptest.NewRecorder()
		r.ServeHTTP(getW2, httptest.NewRequest(http.MethodGet, diagURL, nil))
		require.Equal(t, http.StatusOK, getW2.Code, getW2.Body.String())
		assertPortLabelInGetResponse(t, getW2.Body.Bytes(), "gRPC", "inside")
	})

	t.Run("PUT diagram preserves port label on next GET", func(t *testing.T) {
		r := setupDiagramRouterWithOpenAPIValidation(t)
		tm, diag := createValidTestThreatModelWithDiagram(t, r, "Port Label PUT TM", "Port Label PUT Diagram")
		diagURL := fmt.Sprintf("/threat_models/%s/diagrams/%s", tm.Id.String(), diag.Id.String())

		nodeID := uuid.New().String()
		cellRaw := json.RawMessage(nodeJSONWithPortLabel(nodeID, map[string]any{
			"id":    "top",
			"group": "top",
			"label": map[string]any{
				"text":     "HTTPS",
				"position": map[string]any{"name": "outside"},
			},
		}))
		putBody, err := json.Marshal(map[string]any{
			"name":  diag.Name,
			"type":  "DFD-1.0.0",
			"cells": []json.RawMessage{cellRaw},
		})
		require.NoError(t, err)

		putReq := httptest.NewRequest(http.MethodPut, diagURL, bytes.NewReader(putBody))
		putReq.Header.Set("Content-Type", "application/json")
		putW := httptest.NewRecorder()
		r.ServeHTTP(putW, putReq)
		require.Equal(t, http.StatusOK, putW.Code, putW.Body.String())

		getW := httptest.NewRecorder()
		r.ServeHTTP(getW, httptest.NewRequest(http.MethodGet, diagURL, nil))
		require.Equal(t, http.StatusOK, getW.Code, getW.Body.String())
		assertPortLabelInGetResponse(t, getW.Body.Bytes(), "HTTPS", "outside")
	})

	t.Run("WebSocket collaboration add and update preserve port label on next GET", func(t *testing.T) {
		tmStore, ds, _, tmID := setupStampedStores(t)
		created := createStampedDiagram(t, ds, tmID)
		diagID := created.Id.String()

		nodeID := uuid.New().String()
		addRaw := nodeJSONWithPortLabel(nodeID, map[string]any{
			"id":    "top",
			"group": "top",
			"label": map[string]any{
				"text":     "HTTPS",
				"position": map[string]any{"name": "outside"},
			},
		})
		var addMsg DiagramOperationMessage
		msgBytes := fmt.Sprintf(`{"message_type":"diagram_operation","operation_id":"op-1","operation":{"type":"patch","cells":[{"id":%q,"operation":"add","data":%s}]}}`, nodeID, addRaw)
		require.NoError(t, json.Unmarshal([]byte(msgBytes), &addMsg))

		proc := NewCellOperationProcessor(ds)
		res, err := proc.ProcessCellOperations(diagID, addMsg.Operation)
		require.NoError(t, err)
		require.True(t, res.Valid && res.StateChanged, "collab add must succeed: %+v", res)

		// Verify GET through handler against the same GORM stores.
		origTM, origDiag := ThreatModelStore, DiagramStore
		defer func() { ThreatModelStore, DiagramStore = origTM, origDiag }()
		ThreatModelStore, DiagramStore = tmStore, ds

		gin.SetMode(gin.TestMode)
		r := gin.New()
		handler := NewThreatModelDiagramHandler(NewWebSocketHubForTests())
		r.GET("/threat_models/:threat_model_id/diagrams/:diagram_id", func(c *gin.Context) {
			handler.GetDiagramByID(c, c.Param("threat_model_id"), c.Param("diagram_id"))
		})
		diagURL := fmt.Sprintf("/threat_models/%s/diagrams/%s", tmID, diagID)

		getW := httptest.NewRecorder()
		r.ServeHTTP(getW, httptest.NewRequest(http.MethodGet, diagURL, nil))
		require.Equal(t, http.StatusOK, getW.Code, getW.Body.String())
		assertPortLabelInGetResponse(t, getW.Body.Bytes(), "HTTPS", "outside")

		// Now update the port label via collaboration message (text without position).
		updRaw := nodeJSONWithPortLabel(nodeID, map[string]any{
			"id":    "top",
			"group": "top",
			"label": map[string]any{
				"text": "mTLS",
			},
		})
		var updMsg DiagramOperationMessage
		updBytes := fmt.Sprintf(`{"message_type":"diagram_operation","operation_id":"op-2","operation":{"type":"patch","cells":[{"id":%q,"operation":"update","data":%s}]}}`, nodeID, updRaw)
		require.NoError(t, json.Unmarshal([]byte(updBytes), &updMsg))

		res2, err := proc.ProcessCellOperations(diagID, updMsg.Operation)
		require.NoError(t, err)
		require.True(t, res2.Valid && res2.StateChanged, "collab update must succeed: %+v", res2)

		getW2 := httptest.NewRecorder()
		r.ServeHTTP(getW2, httptest.NewRequest(http.MethodGet, diagURL, nil))
		require.Equal(t, http.StatusOK, getW2.Code, getW2.Body.String())
		assertPortLabelInGetResponse(t, getW2.Body.Bytes(), "mTLS", "")
	})
}

func TestPortLabel_ValidationRulesAcrossWritePaths(t *testing.T) {
	validPorts := []struct {
		name string
		item map[string]any
	}{
		{
			name: "outside position",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS", "position": map[string]any{"name": "outside"}}},
		},
		{
			name: "inside position",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS", "position": map[string]any{"name": "inside"}}},
		},
		{
			name: "top position",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS", "position": map[string]any{"name": "top"}}},
		},
		{
			name: "bottom position",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS", "position": map[string]any{"name": "bottom"}}},
		},
		{
			name: "left position",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS", "position": map[string]any{"name": "left"}}},
		},
		{
			name: "right position",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS", "position": map[string]any{"name": "right"}}},
		},
		{
			name: "text only without position",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS"}},
		},
		{
			name: "max length 256 text",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": strings.Repeat("a", 256)}},
		},
		{
			name: "empty text",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": ""}},
		},
	}

	invalidPorts := []struct {
		name string
		item map[string]any
	}{
		{
			name: "text exceeds 256 chars",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": strings.Repeat("a", 257)}},
		},
		{
			name: "text contains control character",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS\x01"}},
		},
		{
			name: "text contains newline control character",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "line1\nline2"}},
		},
		{
			name: "unknown position name",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS", "position": map[string]any{"name": "diagonal"}}},
		},
		{
			name: "position object missing name",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS", "position": map[string]any{}}},
		},
	}

	// OpenAPI PUT validator
	gin.SetMode(gin.TestMode)
	validator, err := SetupOpenAPIValidation()
	require.NoError(t, err)
	putRouter := gin.New()
	putRouter.Use(validator)
	putRouter.PUT("/threat_models/:threat_model_id/diagrams/:diagram_id", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{})
	})
	putURL := "/threat_models/" + testUUID1 + "/diagrams/" + uuid.New().String()

	for _, tc := range validPorts {
		t.Run("accepts/"+tc.name, func(t *testing.T) {
			nodeID := uuid.New().String()
			cellJSON := nodeJSONWithPortLabel(nodeID, tc.item)

			// 1. PUT OpenAPI validator
			body := `{"name":"D","type":"DFD-1.0.0","cells":[` + cellJSON + `]}`
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, putURL, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			putRouter.ServeHTTP(w, req)
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

			// 2. PATCH validation
			var cellAny any
			require.NoError(t, json.Unmarshal([]byte(cellJSON), &cellAny))
			baseDiag := DfdDiagram{Name: "D", Type: DfdDiagramTypeDFD100, Cells: []DfdDiagram_Cells_Item{}}
			_, err := ApplyPatchOperations(baseDiag, []PatchOperation{pop("replace", "/cells", []any{cellAny})})
			require.NoError(t, err)

			// 3. WebSocket cell schema validation
			var item DfdDiagram_Cells_Item
			require.NoError(t, item.UnmarshalJSON([]byte(cellJSON)))
			require.NoError(t, validateCellSchema(item))
		})
	}

	for _, tc := range invalidPorts {
		t.Run("rejects/"+tc.name, func(t *testing.T) {
			nodeID := uuid.New().String()
			cellJSON := nodeJSONWithPortLabel(nodeID, tc.item)

			// 1. PUT OpenAPI validator
			body := `{"name":"D","type":"DFD-1.0.0","cells":[` + cellJSON + `]}`
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, putURL, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			putRouter.ServeHTTP(w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code, "PUT must reject %s, body=%s", tc.name, w.Body.String())

			// 2. PATCH validation
			var cellAny any
			require.NoError(t, json.Unmarshal([]byte(cellJSON), &cellAny))
			baseDiag := DfdDiagram{Name: "D", Type: DfdDiagramTypeDFD100, Cells: []DfdDiagram_Cells_Item{}}
			_, err := ApplyPatchOperations(baseDiag, []PatchOperation{pop("replace", "/cells", []any{cellAny})})
			require.Error(t, err, "PATCH must reject %s", tc.name)

			// 3. WebSocket cell schema validation
			var item DfdDiagram_Cells_Item
			require.NoError(t, item.UnmarshalJSON([]byte(cellJSON)))
			require.Error(t, validateCellSchema(item), "WebSocket validateCellSchema must reject %s", tc.name)
		})
	}

	// Extra properties on label and label.position must be rejected by the OpenAPI schema (PUT / spec).
	extraPropCases := []struct {
		name string
		item map[string]any
	}{
		{
			name: "extra property on label (markup)",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS", "markup": []any{}}},
		},
		{
			name: "extra property on label.position (args)",
			item: map[string]any{"id": "top", "group": "top", "label": map[string]any{"text": "HTTPS", "position": map[string]any{"name": "outside", "args": map[string]any{"html": "x"}}}},
		},
	}
	for _, tc := range extraPropCases {
		t.Run("rejects_extra_props/"+tc.name, func(t *testing.T) {
			nodeID := uuid.New().String()
			cellJSON := nodeJSONWithPortLabel(nodeID, tc.item)
			body := `{"name":"D","type":"DFD-1.0.0","cells":[` + cellJSON + `]}`
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, putURL, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			putRouter.ServeHTTP(w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code, "PUT must reject %s, body=%s", tc.name, w.Body.String())

			var cellAny any
			require.NoError(t, json.Unmarshal([]byte(cellJSON), &cellAny))
			baseDiag := DfdDiagram{Name: "D", Type: DfdDiagramTypeDFD100, Cells: []DfdDiagram_Cells_Item{}}
			_, err := ApplyPatchOperations(baseDiag, []PatchOperation{pop("replace", "/cells", []any{cellAny})})
			require.Error(t, err, "PATCH must reject %s", tc.name)
		})
	}
}
