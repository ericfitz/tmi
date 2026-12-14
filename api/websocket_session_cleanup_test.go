package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A session created over REST has no WebSocket client until the host connects.
// The periodic cleanup must not reap it in that window: the next
// GET .../collaborate would return 404 for a session the server just reported
// as created (#1359).
func TestCleanupInactiveSessions_KeepsJustCreatedEmptySession(t *testing.T) {
	hub := NewWebSocketHubForTests()
	diagramID := "11111111-1111-4111-8111-111111111111"
	session, err := hub.CreateSession(diagramID, "22222222-2222-4222-8222-222222222222", ResolvedUser{ProviderID: "alice"})
	require.NoError(t, err)

	hub.CleanupInactiveSessions()

	assert.Same(t, session, hub.GetSession(diagramID), "a just-created session with no clients yet must survive the periodic cleanup")
}

// Once the grace period has passed with nobody connected, the empty session is reaped.
func TestCleanupInactiveSessions_ReapsEmptySessionAfterGrace(t *testing.T) {
	hub := NewWebSocketHubForTests()
	diagramID := "33333333-3333-4333-8333-333333333333"
	session, err := hub.CreateSession(diagramID, "22222222-2222-4222-8222-222222222222", ResolvedUser{ProviderID: "alice"})
	require.NoError(t, err)

	session.mu.Lock()
	session.CreatedAt = time.Now().UTC().Add(-emptySessionGracePeriod - time.Second)
	session.mu.Unlock()

	hub.CleanupInactiveSessions()

	assert.Nil(t, hub.GetSession(diagramID), "an empty session older than the grace period must be reaped")
}
