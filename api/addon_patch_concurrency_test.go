package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ericfitz/tmi/api/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func setupAddonConcurrencyTestRouter(t *testing.T) (*gin.Engine, *GormAddonStore, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := filepath.Join(t.TempDir(), "addons.db") + "?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                                   gormlogger.Discard,
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ThreatModel{}, &models.WebhookSubscription{}, &models.Addon{}))

	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	store := NewGormAddonStore(db)

	origAddonStore := GlobalAddonStore
	origAdminStore := GlobalGroupMemberRepository
	originalRequired := RequireIfMatch()
	SetRequireIfMatch(false)
	GlobalAddonStore = store
	GlobalGroupMemberRepository = &mockGroupMemberStoreForAdmin{isAdminResult: true}
	t.Cleanup(func() {
		GlobalAddonStore = origAddonStore
		GlobalGroupMemberRepository = origAdminStore
		SetRequireIfMatch(originalRequired)
	})

	userUUID := uuid.New()
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("userEmail", "admin@example.com")
		c.Set("userID", "admin-provider-id")
		c.Set("userInternalUUID", userUUID.String())
		c.Set("userProvider", "test")
		c.Set("userRole", RoleOwner)
		c.Next()
	})
	r.POST("/addons", CreateAddon)
	r.GET("/addons/:id", GetAddon)
	r.PATCH("/addons/:id", PatchAddon)

	return r, store, db
}

func createTestAddonViaHTTP(t *testing.T, r *gin.Engine) (uuid.UUID, *httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	payload := map[string]any{
		"name":        "Initial Scanner",
		"webhook_id":  uuid.NewString(),
		"description": "Initial description",
		"icon":        "material-symbols:bug_report",
		"objects":     []string{"threat_model"},
	}
	b, err := json.Marshal(payload)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/addons", bytes.NewBuffer(b))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	idStr, _ := body["id"].(string)
	id, err := uuid.Parse(idStr)
	require.NoError(t, err)
	return id, w, body
}

func sendAddonPatchHTTP(r *gin.Engine, id uuid.UUID, ops []map[string]any, headers map[string]string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(ops)
	req := httptest.NewRequest(http.MethodPatch, "/addons/"+id.String(), bytes.NewBuffer(b))
	req.Header.Set("Content-Type", "application/json-patch+json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// TestPatchAddonConcurrency_IfMatchDetectsConflict verifies that concurrent
// PATCH /addons/{id} requests carrying the same If-Match version never silently
// overwrite one another: exactly one succeeds (200 + ETag "2") and all racing
// writers fail with 409 Conflict (version_mismatch).
func TestPatchAddonConcurrency_IfMatchDetectsConflict(t *testing.T) {
	r, store, _ := setupAddonConcurrencyTestRouter(t)
	addonID, createResp, createBody := createTestAddonViaHTTP(t, r)

	assert.Equal(t, `"1"`, createResp.Header().Get("ETag"), "POST /addons must emit initial ETag")
	assert.Equal(t, float64(1), createBody["version"], "POST /addons response must carry version=1")

	const writers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(writers)

	recorders := make([]*httptest.ResponseRecorder, writers)
	for i := 0; i < writers; i++ {
		go func(idx int) {
			defer wg.Done()
			<-start
			recorders[idx] = sendAddonPatchHTTP(
				r,
				addonID,
				[]map[string]any{{"op": "replace", "path": "/name", "value": fmt.Sprintf("Scanner-%d", idx)}},
				map[string]string{"If-Match": `"1"`},
			)
		}(i)
	}
	close(start)
	wg.Wait()

	okCount := 0
	conflictCount := 0
	var winningName string
	for idx, w := range recorders {
		switch w.Code {
		case http.StatusOK:
			okCount++
			winningName = fmt.Sprintf("Scanner-%d", idx)
			assert.Equal(t, `"2"`, w.Header().Get("ETag"))
			var resp map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.Equal(t, float64(2), resp["version"])
		case http.StatusConflict:
			conflictCount++
			assert.Contains(t, w.Body.String(), "version_mismatch")
		default:
			t.Fatalf("unexpected status %d from writer %d: %s", w.Code, idx, w.Body.String())
		}
	}

	assert.Equal(t, 1, okCount, "exactly one concurrent PATCH with If-Match \"1\" must succeed")
	assert.Equal(t, writers-1, conflictCount, "all other concurrent PATCHes with stale If-Match must return 409")

	stored, err := store.Get(t.Context(), addonID)
	require.NoError(t, err)
	assert.Equal(t, winningName, stored.Name)
}

// TestPatchAddonConcurrency_DisjointFieldUpdatesDoNotClobber reproduces the
// lost-update race described in #1283: two concurrent PATCHes touching disjoint
// fields (/name vs /icon) without If-Match must preserve both field changes
// rather than overwriting untouched columns from a stale pre-transaction read.
func TestPatchAddonConcurrency_DisjointFieldUpdatesDoNotClobber(t *testing.T) {
	r, store, db := setupAddonConcurrencyTestRouter(t)
	addonID, _, _ := createTestAddonViaHTTP(t, r)

	// If the handler reads outside a transaction (the pre-#1283 bug), pause the
	// first writer right after its unlocked SELECT until the second writer's
	// /icon PATCH commits, deterministically reproducing the stale overwrite.
	// Once reads happen inside the write transaction (gorm.TxCommitter), no
	// artificial pause runs and SQLite serializes the two transactions cleanly.
	writerAReadOutsideTx := make(chan struct{})
	writerBDone := make(chan struct{})
	var allowHook atomic.Bool
	allowHook.Store(true)

	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:addon_unlocked_read_race", func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Schema == nil || tx.Statement.Schema.Name != "Addon" {
			return
		}
		if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); inTx {
			return
		}
		if allowHook.CompareAndSwap(true, false) {
			close(writerAReadOutsideTx)
			<-writerBDone
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove("test:addon_unlocked_read_race") })

	var wg sync.WaitGroup
	wg.Add(2)

	var respA, respB *httptest.ResponseRecorder
	go func() {
		defer wg.Done()
		respA = sendAddonPatchHTTP(
			r,
			addonID,
			[]map[string]any{{"op": "replace", "path": "/name", "value": "Renamed By A"}},
			nil,
		)
	}()

	go func() {
		defer wg.Done()
		defer close(writerBDone)
		select {
		case <-writerAReadOutsideTx:
		case <-time.After(25 * time.Millisecond):
			allowHook.Store(false)
		}
		respB = sendAddonPatchHTTP(
			r,
			addonID,
			[]map[string]any{{"op": "replace", "path": "/icon", "value": "material-symbols:shield"}},
			nil,
		)
	}()

	wg.Wait()

	require.Equal(t, http.StatusOK, respA.Code, respA.Body.String())
	require.Equal(t, http.StatusOK, respB.Code, respB.Body.String())

	stored, err := store.Get(t.Context(), addonID)
	require.NoError(t, err)
	assert.Equal(t, "Renamed By A", stored.Name, "Writer A's /name update must be preserved")
	assert.Equal(t, "material-symbols:shield", stored.Icon, "Writer B's /icon update must not be clobbered by Writer A")
	assert.Equal(t, "Initial description", stored.Description, "untouched fields must remain intact")

	// Also stress concurrent disjoint-field wildcard PATCHes behind a barrier.
	for iter := 0; iter < 10; iter++ {
		wantName := fmt.Sprintf("Parallel-Name-%d", iter)
		wantDesc := fmt.Sprintf("Parallel-Desc-%d", iter)
		start := make(chan struct{})
		var iterWG sync.WaitGroup
		iterWG.Add(2)
		var r1, r2 *httptest.ResponseRecorder
		go func() {
			defer iterWG.Done()
			<-start
			r1 = sendAddonPatchHTTP(r, addonID, []map[string]any{
				{"op": "replace", "path": "/name", "value": wantName},
			}, map[string]string{"If-Match": "*"})
		}()
		go func() {
			defer iterWG.Done()
			<-start
			r2 = sendAddonPatchHTTP(r, addonID, []map[string]any{
				{"op": "replace", "path": "/description", "value": wantDesc},
			}, map[string]string{"If-Match": "*"})
		}()
		close(start)
		iterWG.Wait()
		require.Equal(t, http.StatusOK, r1.Code, r1.Body.String())
		require.Equal(t, http.StatusOK, r2.Code, r2.Body.String())

		got, getErr := store.Get(t.Context(), addonID)
		require.NoError(t, getErr)
		assert.Equal(t, wantName, got.Name)
		assert.Equal(t, wantDesc, got.Description)
		assert.Equal(t, "material-symbols:shield", got.Icon)
	}
}

// TestPatchAddonOptimisticLocking_Contract covers ETag on GET/PATCH, missing
// If-Match rollout headers vs 428 enforcement, malformed If-Match, rejecting
// /version in JSON Patch, 404 mapping, and version rollback on validation error.
func TestPatchAddonOptimisticLocking_Contract(t *testing.T) {
	r, _, _ := setupAddonConcurrencyTestRouter(t)
	addonID, _, _ := createTestAddonViaHTTP(t, r)

	t.Run("GET emits ETag and version", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/addons/"+addonID.String(), nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, `"1"`, w.Header().Get("ETag"))

		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, float64(1), body["version"])
	})

	t.Run("missing If-Match emits deprecation headers when RequireIfMatch is false", func(t *testing.T) {
		SetRequireIfMatch(false)
		w := sendAddonPatchHTTP(r, addonID, []map[string]any{
			{"op": "replace", "path": "/description", "value": "Updated without If-Match"},
		}, nil)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, VersionDeprecationLink, w.Header().Get("Deprecation"))
		assert.NotEmpty(t, w.Header().Get("Warning"))
		assert.Equal(t, `"2"`, w.Header().Get("ETag"))
	})

	t.Run("missing If-Match returns 428 when RequireIfMatch is true", func(t *testing.T) {
		SetRequireIfMatch(true)
		defer SetRequireIfMatch(false)

		w := sendAddonPatchHTTP(r, addonID, []map[string]any{
			{"op": "replace", "path": "/description", "value": "Blocked without If-Match"},
		}, nil)
		assert.Equal(t, http.StatusPreconditionRequired, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), "if_match_required")
	})

	t.Run("malformed If-Match returns 400", func(t *testing.T) {
		w := sendAddonPatchHTTP(r, addonID, []map[string]any{
			{"op": "replace", "path": "/description", "value": "Bad header"},
		}, map[string]string{"If-Match": "not-an-integer"})
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	})

	t.Run("patching /version path is rejected with 400", func(t *testing.T) {
		w := sendAddonPatchHTTP(r, addonID, []map[string]any{
			{"op": "replace", "path": "/version", "value": 99},
		}, map[string]string{"If-Match": `"2"`})
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	})

	t.Run("invalid patched field rolls back version bump", func(t *testing.T) {
		w := sendAddonPatchHTTP(r, addonID, []map[string]any{
			{"op": "replace", "path": "/name", "value": ""},
		}, map[string]string{"If-Match": `"2"`})
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

		// Version must still be 2 so a valid retry with If-Match "2" succeeds.
		wRetry := sendAddonPatchHTTP(r, addonID, []map[string]any{
			{"op": "replace", "path": "/name", "value": "Valid Retry Name"},
		}, map[string]string{"If-Match": `"2"`})
		require.Equal(t, http.StatusOK, wRetry.Code, wRetry.Body.String())
		assert.Equal(t, `"3"`, wRetry.Header().Get("ETag"))
	})

	t.Run("missing addon with If-Match returns 404 not 500", func(t *testing.T) {
		w := sendAddonPatchHTTP(r, uuid.New(), []map[string]any{
			{"op": "replace", "path": "/name", "value": "Ghost"},
		}, map[string]string{"If-Match": `"1"`})
		assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	})
}

func TestAddonUpgradeAndReferenceRollback(t *testing.T) {
	r, store, db := setupAddonConcurrencyTestRouter(t)
	id, _, _ := createTestAddonViaHTTP(t, r)
	// Recreate the pre-version schema with an existing row.
	require.NoError(t, db.Exec("ALTER TABLE addons DROP COLUMN version").Error)
	require.NoError(t, db.AutoMigrate(&models.Addon{}))
	got, err := store.Get(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, 1, got.Version)
	require.Equal(t, "Initial Scanner", got.Name)
	w := sendAddonPatchHTTP(r, id, []map[string]any{{"op": "add", "path": "/threat_model_id", "value": uuid.NewString()}}, map[string]string{"If-Match": "1"})
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	got, err = store.Get(t.Context(), id)
	require.NoError(t, err)
	require.Nil(t, got.ThreatModelID)
	require.Equal(t, 1, got.Version)
	w = sendAddonPatchHTTP(r, id, []map[string]any{{"op": "remove", "path": "/description"}}, map[string]string{"If-Match": "1"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got, err = store.Get(t.Context(), id)
	require.NoError(t, err)
	require.Empty(t, got.Description)
	require.Equal(t, 2, got.Version)
}

func TestAddonPatchFieldSelection(t *testing.T) {
	require.Equal(t, []string{"Objects", "Parameters"}, touchedAddonStructFields([]PatchOperation{
		{Op: "move", From: "/objects/0", Path: "/parameters/1"}, {Op: "test", Path: "/name"},
	}))
	require.Equal(t, []string{"Icon"}, touchedAddonStructFields([]PatchOperation{{Op: "copy", From: "/description", Path: "/icon"}}))
}
