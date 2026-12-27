package api

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A message that cannot be parsed is logged by size and sender, not by content.
func TestRouteMessage_ParseFailureDoesNotLogText(t *testing.T) {
	readLogs := captureLogs(t)

	err := NewMessageRouter().RouteMessage(&DiagramSession{ID: "session-1"},
		&WebSocketClient{UserID: "user-1"}, []byte(`{"secret-value`))

	assert.Error(t, err)
	var found string
	for line := range strings.SplitSeq(readLogs(), "\n") {
		if strings.Contains(line, "Failed to parse WebSocket message") {
			found = line
		}
	}
	assert.Contains(t, found, "session-1")
	assert.Contains(t, found, "user-1")
	assert.NotContains(t, found, "secret-value")
}
