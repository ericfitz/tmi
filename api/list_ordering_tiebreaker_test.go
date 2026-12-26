package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

func setupTiebreakerTestDB(t *testing.T) (*gorm.DB, *models.User) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:                                   gormlogger.Discard,
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&models.User{},
		&models.ThreatModel{},
		&models.ThreatModelAccess{},
		&models.Diagram{},
		&models.Threat{},
		&models.Document{},
		&models.Asset{},
		&models.Note{},
		&models.Repository{},
		&models.Metadata{},
		&models.TeamRecord{},
		&models.TeamMemberRecord{},
		&models.TeamNoteRecord{},
		&models.ProjectRecord{},
		&models.ProjectNoteRecord{},
		&models.Group{},
		&models.WebhookSubscription{},
		&models.Addon{},
		&models.SurveyTemplate{},
		&models.SurveyResponse{},
		&models.UsabilityFeedback{},
		&models.ContentFeedback{},
		&models.AuditEntry{},
	))

	providerID := "tie-user-sub"
	user := &models.User{
		InternalUUID:   models.DBVarchar(uuid.New().String()),
		Provider:       "test",
		ProviderUserID: models.NewNullableDBVarchar(&providerID),
		Email:          "tie@example.com",
		Name:           "Tie User",
	}
	require.NoError(t, db.Create(user).Error)
	return db, user
}

// Insert tied-timestamp rows in non-sorted ID order so a query without an ID
// tiebreaker returns SQLite's insertion order instead of deterministic ID order.
var (
	tieInsertOrder = []string{
		"00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000001",
		"00000000-0000-0000-0000-000000000002",
	}
	tieAscendingOrder = []string{
		"00000000-0000-0000-0000-000000000001",
		"00000000-0000-0000-0000-000000000002",
		"00000000-0000-0000-0000-000000000003",
	}
	tieDescendingOrder = []string{
		"00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000002",
		"00000000-0000-0000-0000-000000000001",
	}
)

func TestListEndpoints_TiebreakerOrder(t *testing.T) {
	tied := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()

	t.Run("threat_models", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		for i, id := range tieInsertOrder {
			tm := models.ThreatModel{
				ID:                    models.DBVarchar(id),
				OwnerInternalUUID:     user.InternalUUID,
				CreatedByInternalUUID: user.InternalUUID,
				Name:                  models.DBVarchar(fmt.Sprintf("TM %d", i)),
				Alias:                 int32(i + 1),
				CreatedAt:             tied,
				ModifiedAt:            tied,
				StatusUpdated:         tied,
			}
			require.NoError(t, db.Create(&tm).Error)
		}
		store := NewGormThreatModelStore(db)
		items, total, err := store.ListWithCounts(0, 10, nil, nil)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		got := []string{items[0].Id.String(), items[1].Id.String(), items[2].Id.String()}
		assert.Equal(t, tieAscendingOrder, got)
	})

	t.Run("diagrams", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		tm := models.ThreatModel{
			ID:                    models.DBVarchar(uuid.New().String()),
			OwnerInternalUUID:     user.InternalUUID,
			CreatedByInternalUUID: user.InternalUUID,
			Name:                  "Parent TM",
			CreatedAt:             tied,
			ModifiedAt:            tied,
			StatusUpdated:         tied,
		}
		require.NoError(t, db.Create(&tm).Error)
		diagType := "DFD-1.0.0"
		for i, id := range tieInsertOrder {
			d := models.Diagram{
				ID:            models.DBVarchar(id),
				ThreatModelID: tm.ID,
				Name:          models.DBVarchar(fmt.Sprintf("Diag %d", i)),
				Type:          models.NewNullableDBVarchar(&diagType),
				Cells:         models.JSONRaw("[]"),
				Alias:         int32(i + 1),
				CreatedAt:     tied,
				ModifiedAt:    tied,
			}
			require.NoError(t, db.Create(&d).Error)
		}

		origDiagram := DiagramStore
		defer func() { DiagramStore = origDiagram }()
		DiagramStore = NewGormDiagramStore(db)

		tmStore := NewGormThreatModelStore(db)
		diagrams, err := tmStore.loadDiagramsDynamically(string(tm.ID))
		require.NoError(t, err)
		require.NotNil(t, diagrams)
		require.Len(t, *diagrams, 3)
		got := []string{(*diagrams)[0].Id.String(), (*diagrams)[1].Id.String(), (*diagrams)[2].Id.String()}
		assert.Equal(t, tieAscendingOrder, got)
	})

	t.Run("teams", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		for i, id := range tieInsertOrder {
			rec := models.TeamRecord{
				ID:                    models.DBVarchar(id),
				Name:                  models.DBVarchar(fmt.Sprintf("Team %d", i)),
				CreatedByInternalUUID: user.InternalUUID,
				CreatedAt:             tied,
				ModifiedAt:            tied,
			}
			require.NoError(t, db.Create(&rec).Error)
		}
		store := NewGormTeamStore(db)
		items, total, err := store.List(ctx, 10, 0, nil, string(user.InternalUUID), true)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		got := []string{items[0].Id.String(), items[1].Id.String(), items[2].Id.String()}
		assert.Equal(t, tieAscendingOrder, got)
	})

	t.Run("projects", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		team := models.TeamRecord{
			ID:                    models.DBVarchar(uuid.New().String()),
			Name:                  "Parent Team",
			CreatedByInternalUUID: user.InternalUUID,
			CreatedAt:             tied,
			ModifiedAt:            tied,
		}
		require.NoError(t, db.Create(&team).Error)
		for i, id := range tieInsertOrder {
			rec := models.ProjectRecord{
				ID:                    models.DBVarchar(id),
				Name:                  models.DBVarchar(fmt.Sprintf("Proj %d", i)),
				TeamID:                team.ID,
				CreatedByInternalUUID: user.InternalUUID,
				CreatedAt:             tied,
				ModifiedAt:            tied,
			}
			require.NoError(t, db.Create(&rec).Error)
		}
		store := NewGormProjectStore(db)
		items, total, err := store.List(ctx, 10, 0, nil, string(user.InternalUUID), true)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		got := []string{items[0].Id.String(), items[1].Id.String(), items[2].Id.String()}
		assert.Equal(t, tieAscendingOrder, got)
	})

	t.Run("admin_groups", func(t *testing.T) {
		db, _ := setupTiebreakerTestDB(t)
		for i, id := range tieInsertOrder {
			g := models.Group{
				InternalUUID: models.DBVarchar(id),
				Provider:     "tmi",
				GroupName:    models.DBVarchar(fmt.Sprintf("group-%d", i)),
				FirstUsed:    tied,
				LastUsed:     tied,
				UsageCount:   1,
			}
			require.NoError(t, db.Create(&g).Error)
		}
		repo := NewGormGroupRepository(db)
		items, err := repo.List(ctx, GroupFilter{Limit: 10})
		require.NoError(t, err)
		require.Len(t, items, 3)
		got := []string{items[0].InternalUUID.String(), items[1].InternalUUID.String(), items[2].InternalUUID.String()}
		assert.Equal(t, tieAscendingOrder, got)
	})

	t.Run("webhook_subscriptions", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		tmID := uuid.New().String()
		for i, id := range tieInsertOrder {
			sub := models.WebhookSubscription{
				ID:                models.DBVarchar(id),
				OwnerInternalUUID: user.InternalUUID,
				ThreatModelID:     models.NewNullableDBVarchar(&tmID),
				Name:              models.DBVarchar(fmt.Sprintf("Sub %d", i)),
				URL:               "https://example.com/hook",
				Events:            models.StringArray{"threat_model.created"},
				Status:            "active",
				CreatedAt:         tied,
				ModifiedAt:        tied,
			}
			require.NoError(t, db.Create(&sub).Error)
		}
		store := NewGormWebhookSubscriptionStore(db)
		all := store.List(ctx, 0, 10, nil)
		require.Len(t, all, 3)
		assert.Equal(t, tieAscendingOrder, []string{all[0].Id.String(), all[1].Id.String(), all[2].Id.String()})

		byOwner, err := store.ListByOwner(ctx, string(user.InternalUUID), 0, 10)
		require.NoError(t, err)
		require.Len(t, byOwner, 3)
		assert.Equal(t, tieAscendingOrder, []string{byOwner[0].Id.String(), byOwner[1].Id.String(), byOwner[2].Id.String()})

		byTM, err := store.ListByThreatModel(ctx, tmID, 0, 10)
		require.NoError(t, err)
		require.Len(t, byTM, 3)
		assert.Equal(t, tieAscendingOrder, []string{byTM[0].Id.String(), byTM[1].Id.String(), byTM[2].Id.String()})
	})

	t.Run("addons", func(t *testing.T) {
		db, _ := setupTiebreakerTestDB(t)
		whID := uuid.New()
		for i, id := range tieInsertOrder {
			a := models.Addon{
				ID:        models.DBVarchar(id),
				Name:      models.DBVarchar(fmt.Sprintf("Addon %d", i)),
				WebhookID: models.DBVarchar(whID.String()),
				Objects:   models.StringArray{"threat_model"},
				CreatedAt: tied,
			}
			require.NoError(t, db.Create(&a).Error)
		}
		store := NewGormAddonStore(db)
		items, total, err := store.List(ctx, 10, 0, nil)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		assert.Equal(t, tieAscendingOrder, []string{items[0].ID.String(), items[1].ID.String(), items[2].ID.String()})

		byWH, err := store.GetByWebhookID(ctx, whID)
		require.NoError(t, err)
		require.Len(t, byWH, 3)
		assert.Equal(t, tieAscendingOrder, []string{byWH[0].ID.String(), byWH[1].ID.String(), byWH[2].ID.String()})
	})

	t.Run("surveys", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		for i, id := range tieInsertOrder {
			s := models.SurveyTemplate{
				ID:                    models.DBVarchar(id),
				Name:                  models.DBVarchar(fmt.Sprintf("Survey %d", i)),
				Version:               "1.0",
				Status:                "active",
				SurveyJSON:            models.JSONRaw(`{"pages":[]}`),
				CreatedByInternalUUID: user.InternalUUID,
				CreatedAt:             tied,
				ModifiedAt:            tied,
			}
			require.NoError(t, db.Create(&s).Error)
		}
		store := NewGormSurveyStore(db)
		items, total, err := store.List(ctx, 10, 0, nil)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		assert.Equal(t, tieAscendingOrder, []string{items[0].Id.String(), items[1].Id.String(), items[2].Id.String()})
	})

	t.Run("survey_responses", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		tmplID := uuid.New().String()
		require.NoError(t, db.Create(&models.SurveyTemplate{
			ID:                    models.DBVarchar(tmplID),
			Name:                  "Parent Survey",
			Version:               "1.0",
			Status:                "active",
			SurveyJSON:            models.JSONRaw(`{"pages":[]}`),
			CreatedByInternalUUID: user.InternalUUID,
			CreatedAt:             tied,
			ModifiedAt:            tied,
		}).Error)
		ownerUUID := string(user.InternalUUID)
		for _, id := range tieInsertOrder {
			r := models.SurveyResponse{
				ID:                models.DBVarchar(id),
				TemplateID:        models.DBVarchar(tmplID),
				TemplateVersion:   "1.0",
				Status:            "draft",
				Answers:           models.JSONRaw(`{}`),
				OwnerInternalUUID: models.NewNullableDBVarchar(&ownerUUID),
				CreatedAt:         tied,
				ModifiedAt:        tied,
			}
			require.NoError(t, db.Create(&r).Error)
		}
		store := NewGormSurveyResponseStore(db)
		items, total, err := store.List(ctx, 10, 0, nil)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		assert.Equal(t, tieAscendingOrder, []string{items[0].Id.String(), items[1].Id.String(), items[2].Id.String()})
	})

	t.Run("usability_feedback", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		for _, id := range tieInsertOrder {
			fb := models.UsabilityFeedback{
				ID:        models.DBVarchar(id),
				Sentiment: "up",
				Surface:   "tm_list",
				ClientID:  "tmi-ux",
				CreatedBy: user.InternalUUID,
				CreatedAt: tied,
			}
			require.NoError(t, db.Create(&fb).Error)
		}
		repo := NewGormUsabilityFeedbackRepository(db)
		items, err := repo.List(ctx, UsabilityFeedbackListFilter{}, 0, 10)
		require.NoError(t, err)
		require.Len(t, items, 3)
		assert.Equal(t, tieAscendingOrder, []string{string(items[0].ID), string(items[1].ID), string(items[2].ID)})
	})

	t.Run("content_feedback", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		tmID := uuid.New().String()
		for _, id := range tieInsertOrder {
			fb := models.ContentFeedback{
				ID:            models.DBVarchar(id),
				ThreatModelID: models.DBVarchar(tmID),
				TargetType:    "note",
				TargetID:      models.DBVarchar(uuid.New().String()),
				Sentiment:     "up",
				ClientID:      "tmi-ux",
				CreatedBy:     user.InternalUUID,
				CreatedAt:     tied,
			}
			require.NoError(t, db.Create(&fb).Error)
		}
		repo := NewGormContentFeedbackRepository(db)
		items, err := repo.List(ctx, tmID, ContentFeedbackListFilter{}, 0, 10)
		require.NoError(t, err)
		require.Len(t, items, 3)
		assert.Equal(t, tieAscendingOrder, []string{string(items[0].ID), string(items[1].ID), string(items[2].ID)})
	})

	t.Run("team_notes", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		teamID := uuid.New().String()
		require.NoError(t, db.Create(&models.TeamRecord{
			ID:                    models.DBVarchar(teamID),
			Name:                  "Parent Team",
			CreatedByInternalUUID: user.InternalUUID,
			CreatedAt:             tied,
			ModifiedAt:            tied,
		}).Error)
		for i, id := range tieInsertOrder {
			n := models.TeamNoteRecord{
				ID:         models.DBVarchar(id),
				TeamID:     models.DBVarchar(teamID),
				Name:       models.DBVarchar(fmt.Sprintf("Note %d", i)),
				Content:    "content",
				Sharable:   models.DBBool(true),
				CreatedAt:  tied,
				ModifiedAt: tied,
			}
			require.NoError(t, db.Create(&n).Error)
		}
		store := NewGormTeamNoteStore(db)
		items, total, err := store.List(ctx, teamID, 0, 10, true)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		assert.Equal(t, tieAscendingOrder, []string{items[0].Id.String(), items[1].Id.String(), items[2].Id.String()})
	})

	t.Run("project_notes", func(t *testing.T) {
		db, user := setupTiebreakerTestDB(t)
		teamID := uuid.New().String()
		projectID := uuid.New().String()
		require.NoError(t, db.Create(&models.ProjectRecord{
			ID:                    models.DBVarchar(projectID),
			Name:                  "Parent Project",
			TeamID:                models.DBVarchar(teamID),
			CreatedByInternalUUID: user.InternalUUID,
			CreatedAt:             tied,
			ModifiedAt:            tied,
		}).Error)
		for i, id := range tieInsertOrder {
			n := models.ProjectNoteRecord{
				ID:         models.DBVarchar(id),
				ProjectID:  models.DBVarchar(projectID),
				Name:       models.DBVarchar(fmt.Sprintf("Note %d", i)),
				Content:    "content",
				Sharable:   models.DBBool(true),
				CreatedAt:  tied,
				ModifiedAt: tied,
			}
			require.NoError(t, db.Create(&n).Error)
		}
		store := NewGormProjectNoteStore(db)
		items, total, err := store.List(ctx, projectID, 0, 10, true)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		assert.Equal(t, tieAscendingOrder, []string{items[0].Id.String(), items[1].Id.String(), items[2].Id.String()})
	})

	t.Run("object_audit_trail", func(t *testing.T) {
		db, _ := setupTiebreakerTestDB(t)
		tmID := uuid.New().String()
		objID := uuid.New().String()
		for _, id := range []string{
			"00000000-0000-0000-0000-000000000001",
			"00000000-0000-0000-0000-000000000003",
			"00000000-0000-0000-0000-000000000002",
		} {
			e := models.AuditEntry{
				ID:               models.DBVarchar(id),
				ThreatModelID:    models.DBVarchar(tmID),
				ObjectType:       "threat",
				ObjectID:         models.DBVarchar(objID),
				ChangeType:       "updated",
				ActorEmail:       "tie@example.com",
				ActorProvider:    "test",
				ActorProviderID:  "tie-user-sub",
				ActorDisplayName: "Tie User",
				CreatedAt:        tied,
			}
			require.NoError(t, db.Create(&e).Error)
		}
		svc := NewGormAuditService(db)
		items, total, err := svc.GetObjectAuditTrail(ctx, "threat", objID, 0, 10)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		assert.Equal(t, tieDescendingOrder, []string{items[0].ID, items[1].ID, items[2].ID})
	})

	t.Run("webhook_deliveries_redis_and_handler", func(t *testing.T) {
		store, rctx := setupDeliveryRedisStore(t)
		subID := uuid.New()
		callerUUID := uuid.New()
		ids := []uuid.UUID{
			uuid.MustParse("00000000-0000-0000-0000-000000000003"),
			uuid.MustParse("00000000-0000-0000-0000-000000000001"),
			uuid.MustParse("00000000-0000-0000-0000-000000000002"),
		}
		for _, id := range ids {
			rec := &WebhookDeliveryRecord{
				ID:             id,
				SubscriptionID: subID,
				EventType:      "threat_model.updated",
				Payload:        `{}`,
				Status:         DeliveryStatusPending,
				InvokedByUUID:  &callerUUID,
				CreatedAt:      tied,
				LastActivityAt: tied,
			}
			require.NoError(t, store.Create(rctx, rec))
		}

		// Force tied timestamps in Redis (Create overwrites CreatedAt with time.Now()).
		for _, id := range ids {
			rec, err := store.Get(rctx, id)
			require.NoError(t, err)
			rec.CreatedAt = tied
			require.NoError(t, store.Update(rctx, rec))
		}

		// Run multiple times because Redis SCAN order is hash-table order.
		for range 5 {
			all, total, err := store.ListAll(rctx, 10, 0)
			require.NoError(t, err)
			require.Equal(t, 3, total)
			assert.Equal(t, tieAscendingOrder, []string{all[0].ID.String(), all[1].ID.String(), all[2].ID.String()})

			bySub, total, err := store.ListBySubscription(rctx, subID, 10, 0)
			require.NoError(t, err)
			require.Equal(t, 3, total)
			assert.Equal(t, tieAscendingOrder, []string{bySub[0].ID.String(), bySub[1].ID.String(), bySub[2].ID.String()})
		}

		// Verify ListMyWebhookDeliveries also breaks ties deterministically.
		origStore := GlobalWebhookDeliveryRedisStore
		origSubStore := GlobalWebhookSubscriptionStore
		defer func() {
			GlobalWebhookDeliveryRedisStore = origStore
			GlobalWebhookSubscriptionStore = origSubStore
		}()
		GlobalWebhookDeliveryRedisStore = store
		GlobalWebhookSubscriptionStore = nil

		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.GET("/me/webhooks/deliveries", func(c *gin.Context) {
			c.Set("userEmail", "invoker@example.com")
			c.Set("userProvider", "test")
			c.Set("userID", "invoker-sub")
			c.Set("userInternalUUID", callerUUID.String())
			ListMyWebhookDeliveries(c, ListMyWebhookDeliveriesParams{})
		})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/me/webhooks/deliveries", nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var resp ListWebhookDeliveriesResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.Len(t, resp.Deliveries, 3)
		assert.Equal(t, tieAscendingOrder, []string{
			resp.Deliveries[0].Id.String(),
			resp.Deliveries[1].Id.String(),
			resp.Deliveries[2].Id.String(),
		})
	})
}
