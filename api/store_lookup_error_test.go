package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ericfitz/tmi/auth/db"
	"github.com/ericfitz/tmi/internal/dberrors"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failingThreatModelStore fails every load, like a database outage.
type failingThreatModelStore struct {
	MockThreatModelStore
	err error
}

func (s *failingThreatModelStore) Get(string) (ThreatModel, error) {
	return ThreatModel{}, s.err
}

func (s *failingThreatModelStore) GetIncludingDeleted(string) (ThreatModel, error) {
	return ThreatModel{}, s.err
}

func (s *failingThreatModelStore) GetAuthorization(string) ([]Authorization, User, error) {
	return nil, User{}, s.err
}

func (s *failingThreatModelStore) GetAuthorizationIncludingDeleted(string) ([]Authorization, User, error) {
	return nil, User{}, s.err
}

// TestStoreLookup_FailureIsNotReportedAs404 covers #1405: only a real not-found error
// is a 404. The middleware runs before every threat model handler, so it has to
// get this right for the handlers' own checks to matter.
func TestStoreLookup_FailureIsNotReportedAs404(t *testing.T) {
	gin.SetMode(gin.TestMode)
	saved := ThreatModelStore
	t.Cleanup(func() { ThreatModelStore = saved })
	id := uuid.New()

	metadata := NewGenericMetadataHandler(nil, "threat_model", "threat_model_id",
		func(context.Context, uuid.UUID) error {
			_, err := ThreatModelStore.Get(id.String())
			return err
		})
	paths := map[string]func(c *gin.Context){
		"threat model middleware": func(c *gin.Context) {
			c.Set("userEmail", "user@example.com")
			ThreatModelMiddleware()(c)
		},
		"authz middleware": func(c *gin.Context) {
			c.Set("userEmail", "user@example.com")
			enforceOwnership(c, "reader")
		},
		"metadata parent check": func(c *gin.Context) { metadata.checkParentExists(c, id) },
		"restore":               func(c *gin.Context) { HandleRestoreThreatModel(c, id.String()) },
		"child restore":         func(c *gin.Context) { HandleRestoreDiagram(c, id.String(), id.String()) },
	}
	cases := []struct {
		name   string
		err    error
		status int
	}{
		{"missing", ErrThreatModelNotFound, http.StatusNotFound},
		{"transient", dberrors.Wrap(errors.New("connection refused"), dberrors.ErrTransient), http.StatusServiceUnavailable},
		{"unclassified", errors.New("boom: secret detail"), http.StatusInternalServerError},
	}
	for name, run := range paths {
		for _, tc := range cases {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				ThreatModelStore = &failingThreatModelStore{err: tc.err}
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodGet, "/threat_models/"+id.String(), nil)

				run(c)

				assert.Equal(t, tc.status, w.Code)
				assert.True(t, c.IsAborted())
				assert.NotContains(t, w.Body.String(), "secret detail")
			})
		}
	}
}

// A malformed ID names no threat model: it stays a 404, not a 500.
func TestStoreLookup_MalformedIDIsNotFound(t *testing.T) {
	s := &GormThreatModelStore{}
	_, err := s.Get("not-a-uuid")
	assert.ErrorIs(t, err, dberrors.ErrNotFound)
	_, _, err = s.GetAuthorization("not-a-uuid")
	assert.ErrorIs(t, err, dberrors.ErrNotFound)
}

// A missing delivery record is a 404; an unreachable Redis is not.
func TestStoreLookup_WebhookDeliveryErrors(t *testing.T) {
	_, mini := setupTestRedis(t)
	redisDB, err := db.NewRedisDB(db.RedisConfig{Host: mini.Host(), Port: mini.Port()})
	require.NoError(t, err)
	t.Cleanup(func() { _ = redisDB.Close() })
	store := NewWebhookDeliveryRedisStore(redisDB)

	_, err = store.Get(context.Background(), uuid.New())
	assert.ErrorIs(t, err, dberrors.ErrNotFound)

	mini.Close()
	_, err = store.Get(context.Background(), uuid.New())
	assert.ErrorIs(t, err, dberrors.ErrTransient)
}

// A webhook PATCH blames the client only when the threat model is missing.
func TestStoreLookup_WebhookPatchThreatModel(t *testing.T) {
	saved := ThreatModelStore
	t.Cleanup(func() { ThreatModelStore = saved })
	tmID := uuid.New()
	patched := DBWebhookSubscription{ThreatModelId: &tmID}
	for err, status := range map[error]int{
		ErrThreatModelNotFound:   http.StatusBadRequest,
		dberrors.ErrTransient:    http.StatusServiceUnavailable,
		errors.New("unexpected"): http.StatusInternalServerError,
	} {
		ThreatModelStore = &failingThreatModelStore{err: err}
		reqErr := (&Server{}).validatePatchedWebhookSubscription(context.Background(), patched, DBWebhookSubscription{}, nil)
		require.NotNil(t, reqErr)
		assert.Equal(t, status, reqErr.Status, err.Error())
	}
}
