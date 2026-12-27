package workflows

import (
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ericfitz/tmi/test/integration/framework"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// TestDiagramWebSocketRejectsInvalidOperationIntegration checks that a live edit
// with an invalid cell reaches neither the other user nor storage, and that the
// valid edit after it reaches both.
func TestDiagramWebSocketRejectsInvalidOperationIntegration(t *testing.T) {
	if os.Getenv("INTEGRATION_TESTS") != "true" {
		t.Skip("Skipping integration test (set INTEGRATION_TESTS=true to run)")
	}
	serverURL := os.Getenv("TMI_SERVER_URL")
	if serverURL == "" {
		serverURL = "http://localhost:8080"
	}
	if err := framework.EnsureOAuthStubRunning(); err != nil {
		t.Fatalf("OAuth stub not running: %v\nPlease run: make start-oauth-stub", err)
	}
	login := func(userID string) *framework.IntegrationClient {
		tokens, err := framework.AuthenticateUser(userID)
		framework.AssertNoError(t, err, "Authentication failed")
		client, err := framework.NewClient(serverURL, tokens)
		framework.AssertNoError(t, err, "Failed to create integration client")
		return client
	}
	do := func(client *framework.IntegrationClient, req framework.Request) *framework.Response {
		resp, err := client.Do(req)
		framework.AssertNoError(t, err, req.Method+" "+req.Path)
		return resp
	}
	bobID := framework.UniqueUserID()
	alice, bob := login(framework.UniqueUserID()), login(bobID)

	resp := do(alice, framework.Request{Method: "POST", Path: "/threat_models",
		Body: framework.NewThreatModelFixture().WithName("Live Edit Cells")})
	framework.AssertStatusCreated(t, resp)
	tmPath := "/threat_models/" + framework.ExtractID(t, resp, "id")
	defer do(alice, framework.Request{Method: "DELETE", Path: tmPath})

	framework.AssertStatusOK(t, do(alice, framework.Request{Method: "PATCH", Path: tmPath,
		Body: []map[string]any{{"op": "add", "path": "/authorization/-", "value": map[string]any{
			"principal_type": "user", "provider": "tmi", "provider_id": bobID + "@tmi.local", "role": "writer",
		}}}}))

	resp = do(alice, framework.Request{Method: "POST", Path: tmPath + "/diagrams",
		Body: map[string]any{"name": "D", "type": "DFD-1.0.0"}})
	framework.AssertStatusCreated(t, resp)
	path := tmPath + "/diagrams/" + framework.ExtractID(t, resp, "id")

	resp = do(alice, framework.Request{Method: "POST", Path: path + "/collaborate"})
	framework.AssertStatusCreated(t, resp)
	sessionID := framework.ExtractID(t, resp, "session_id")
	defer do(alice, framework.Request{Method: "DELETE", Path: path + "/collaborate"})

	// readUntil returns the next message whose type is one of types.
	readUntil := func(conn *websocket.Conn, types ...string) map[string]any {
		framework.AssertNoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)), "set read deadline")
		for {
			var msg map[string]any
			framework.AssertNoError(t, conn.ReadJSON(&msg), "read, waiting for "+strings.Join(types, " or "))
			for _, want := range types {
				if msg["message_type"] == want {
					return msg
				}
			}
		}
	}
	dial := func(client *framework.IntegrationClient) *websocket.Conn {
		resp := do(client, framework.Request{Method: "GET", Path: "/ws/ticket",
			QueryParams: map[string]string{"session_id": sessionID}})
		framework.AssertStatusOK(t, resp)
		var body struct {
			Ticket string `json:"ticket"`
		}
		framework.AssertNoError(t, resp.DecodeJSON(&body), "decode ticket")
		query := url.Values{"session_id": {sessionID}, "ticket": {body.Ticket}}
		wsURL := "ws" + strings.TrimPrefix(serverURL, "http") + path + "/ws?" + query.Encode()
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		framework.AssertNoError(t, err, "WebSocket dial failed")
		t.Cleanup(func() { _ = conn.Close() })
		readUntil(conn, "diagram_state") // the server has registered the client
		return conn
	}
	aliceConn, bobConn := dial(alice), dial(bob)

	add := func(id string, extra map[string]any) {
		data := map[string]any{"id": id, "shape": "process", "x": 1, "y": 2, "width": 120, "height": 60}
		for k, v := range extra {
			data[k] = v
		}
		framework.AssertNoError(t, aliceConn.WriteJSON(map[string]any{
			"message_type": "diagram_operation_request",
			"operation_id": uuid.NewString(),
			"operation": map[string]any{"type": "patch", "cells": []map[string]any{
				{"id": id, "operation": "add", "data": data},
			}},
		}), "send operation")
	}
	const invalidID = "55555555-5555-4555-8555-000000000001"
	const validID = "55555555-5555-4555-8555-000000000002"
	add(invalidID, map[string]any{"bogus": 1})
	add(validID, nil)

	rejected := readUntil(aliceConn, "operation_rejected")
	if rejected["reason"] != "validation_failed" {
		t.Fatalf("rejection reason: %v", rejected)
	}

	// Messages arrive in order, so the first event Bob sees is the valid one.
	event, err := json.Marshal(readUntil(bobConn, "diagram_operation_event", "operation_rejected"))
	framework.AssertNoError(t, err, "encode event")
	if !strings.Contains(string(event), validID) || strings.Contains(string(event), invalidID) {
		t.Fatalf("second user received: %s", event)
	}

	resp = do(alice, framework.Request{Method: "GET", Path: path})
	framework.AssertStatusOK(t, resp)
	var got struct {
		Cells []map[string]any `json:"cells"`
	}
	framework.AssertNoError(t, json.Unmarshal(resp.Body, &got), "decode diagram")
	if len(got.Cells) != 1 || got.Cells[0]["id"] != validID {
		t.Fatalf("stored cells: %s", resp.Body)
	}
}
