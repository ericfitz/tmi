package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ericfitz/tmi/api/models"
	"github.com/ericfitz/tmi/api/validation"
	"github.com/ericfitz/tmi/auth/db"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGormDeletionRepository_DeleteUserAndData_NoThreatModels(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create a user with no threat models
	user := tdb.SeedUser(t, "test@example.com", "google")

	result, err := repo.DeleteUserAndData(context.Background(), string(user.Email))
	require.NoError(t, err)

	assert.Equal(t, "test@example.com", result.UserEmail)
	assert.Equal(t, 0, result.ThreatModelsTransferred)
	assert.Equal(t, 0, result.ThreatModelsDeleted)

	// Verify user is deleted
	var count int64
	tdb.DB.Model(&models.User{}).Where("email = ?", "test@example.com").Count(&count)
	assert.Equal(t, int64(0), count)
}

func TestGormDeletionRepository_DeleteUserAndData_TransfersOwnership(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create user to delete
	userToDelete := tdb.SeedUser(t, "delete@example.com", "google")

	// Create alternate owner
	alternateOwner := tdb.SeedUser(t, "alternate@example.com", "google")

	// Create threat model owned by user to delete
	tm := tdb.SeedThreatModel(t, string(userToDelete.InternalUUID), "Test TM")

	// Grant alternate owner "owner" role via threat_model_access
	altOwnerUUID := string(alternateOwner.InternalUUID)
	tdb.SeedThreatModelAccess(t, string(tm.ID), &altOwnerUUID, nil, "user", "owner")

	result, err := repo.DeleteUserAndData(context.Background(), "delete@example.com")
	require.NoError(t, err)

	assert.Equal(t, 1, result.ThreatModelsTransferred)
	assert.Equal(t, 0, result.ThreatModelsDeleted)

	// Verify threat model ownership transferred
	var updatedTM models.ThreatModel
	err = tdb.DB.First(&updatedTM, "id = ?", tm.ID).Error
	require.NoError(t, err)
	assert.Equal(t, alternateOwner.InternalUUID, updatedTM.OwnerInternalUUID)

	// Verify user is deleted
	var count int64
	tdb.DB.Model(&models.User{}).Where("email = ?", "delete@example.com").Count(&count)
	assert.Equal(t, int64(0), count)
}

func TestGormDeletionRepository_DeleteUserAndData_DeletesOrphaned(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create user to delete
	userToDelete := tdb.SeedUser(t, "delete@example.com", "google")

	// Create threat model owned by user (no alternate owners)
	tm := tdb.SeedThreatModel(t, string(userToDelete.InternalUUID), "Orphaned TM")

	result, err := repo.DeleteUserAndData(context.Background(), "delete@example.com")
	require.NoError(t, err)

	assert.Equal(t, 0, result.ThreatModelsTransferred)
	assert.Equal(t, 1, result.ThreatModelsDeleted)

	// Verify threat model is deleted
	var count int64
	tdb.DB.Model(&models.ThreatModel{}).Where("id = ?", tm.ID).Count(&count)
	assert.Equal(t, int64(0), count)
}

func TestGormDeletionRepository_DeleteUserAndData_MixedScenario(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create user to delete
	userToDelete := tdb.SeedUser(t, "delete@example.com", "google")

	// Create alternate owner
	alternateOwner := tdb.SeedUser(t, "alternate@example.com", "google")

	// Create TM that will be transferred (has alternate owner)
	tmTransfer := tdb.SeedThreatModel(t, string(userToDelete.InternalUUID), "Transferable TM")
	altOwnerUUID2 := string(alternateOwner.InternalUUID)
	tdb.SeedThreatModelAccess(t, string(tmTransfer.ID), &altOwnerUUID2, nil, "user", "owner")

	// Create TM that will be deleted (no alternate owner)
	tmDelete := tdb.SeedThreatModel(t, string(userToDelete.InternalUUID), "Orphaned TM")

	result, err := repo.DeleteUserAndData(context.Background(), "delete@example.com")
	require.NoError(t, err)

	assert.Equal(t, 1, result.ThreatModelsTransferred)
	assert.Equal(t, 1, result.ThreatModelsDeleted)

	// Verify transferred TM still exists
	var countTransfer int64
	tdb.DB.Model(&models.ThreatModel{}).Where("id = ?", tmTransfer.ID).Count(&countTransfer)
	assert.Equal(t, int64(1), countTransfer)

	// Verify deleted TM is gone
	var countDelete int64
	tdb.DB.Model(&models.ThreatModel{}).Where("id = ?", tmDelete.ID).Count(&countDelete)
	assert.Equal(t, int64(0), countDelete)
}

func TestGormDeletionRepository_DeleteUserAndData_UserNotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	result, err := repo.DeleteUserAndData(context.Background(), "nonexistent@example.com")

	assert.Nil(t, result)
	assert.Error(t, err)
	assert.True(t, errors.Is(err, ErrUserNotFound), "expected ErrUserNotFound, got: %v", err)
}

func TestGormDeletionRepository_DeleteUserAndData_CleansPermissions(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create user to delete
	userToDelete := tdb.SeedUser(t, "delete@example.com", "google")

	// Create another user who owns a TM
	owner := tdb.SeedUser(t, "owner@example.com", "google")
	tm := tdb.SeedThreatModel(t, string(owner.InternalUUID), "Owner's TM")

	// Grant the user to delete reader access
	userToDeleteUUID := string(userToDelete.InternalUUID)
	tdb.SeedThreatModelAccess(t, string(tm.ID), &userToDeleteUUID, nil, "user", "reader")

	// Delete the user
	_, err := repo.DeleteUserAndData(context.Background(), "delete@example.com")
	require.NoError(t, err)

	// Verify the user's access record is cleaned up
	var count int64
	tdb.DB.Model(&models.ThreatModelAccess{}).
		Where("user_internal_uuid = ?", userToDelete.InternalUUID).
		Count(&count)
	assert.Equal(t, int64(0), count)

	// Verify threat model still exists (owned by different user)
	var tmCount int64
	tdb.DB.Model(&models.ThreatModel{}).Where("id = ?", tm.ID).Count(&tmCount)
	assert.Equal(t, int64(1), tmCount)
}

func TestGormDeletionRepository_DeleteGroupAndData_NoThreatModels(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create a group with no threat models
	group := tdb.SeedGroup(t, "*", "test-group")

	result, err := repo.DeleteGroupAndData(context.Background(), string(group.InternalUUID))
	require.NoError(t, err)

	assert.Equal(t, "test-group", result.GroupName)
	assert.Equal(t, 0, result.ThreatModelsDeleted)
	assert.Equal(t, 0, result.ThreatModelsRetained)

	// Verify group is deleted
	var count int64
	tdb.DB.Model(&models.Group{}).Where("internal_uuid = ?", group.InternalUUID).Count(&count)
	assert.Equal(t, int64(0), count)
}

func TestGormDeletionRepository_DeleteGroupAndData_DeletesOrphaned(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create a group
	group := tdb.SeedGroup(t, "*", "test-group")

	// Create threat model owned by the group
	tm := tdb.SeedThreatModel(t, string(group.InternalUUID), "Group TM")

	result, err := repo.DeleteGroupAndData(context.Background(), string(group.InternalUUID))
	require.NoError(t, err)

	assert.Equal(t, 1, result.ThreatModelsDeleted)
	assert.Equal(t, 0, result.ThreatModelsRetained)

	// Verify threat model is deleted
	var count int64
	tdb.DB.Model(&models.ThreatModel{}).Where("id = ?", tm.ID).Count(&count)
	assert.Equal(t, int64(0), count)
}

func TestGormDeletionRepository_DeleteGroupAndData_RetainsWithUserOwners(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create a group and a user
	group := tdb.SeedGroup(t, "*", "test-group")
	user := tdb.SeedUser(t, "user@example.com", "google")

	// Create threat model owned by the group
	tm := tdb.SeedThreatModel(t, string(group.InternalUUID), "Group TM")

	// Add user as owner via threat_model_access
	userUUID3 := string(user.InternalUUID)
	tdb.SeedThreatModelAccess(t, string(tm.ID), &userUUID3, nil, "user", "owner")

	result, err := repo.DeleteGroupAndData(context.Background(), string(group.InternalUUID))
	require.NoError(t, err)

	assert.Equal(t, 0, result.ThreatModelsDeleted)
	assert.Equal(t, 1, result.ThreatModelsRetained)

	// Verify threat model still exists
	var count int64
	tdb.DB.Model(&models.ThreatModel{}).Where("id = ?", tm.ID).Count(&count)
	assert.Equal(t, int64(1), count)
}

func TestGormDeletionRepository_DeleteGroupAndData_GroupNotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Use a random UUID that doesn't exist
	result, err := repo.DeleteGroupAndData(context.Background(), "00000000-0000-0000-0000-000000000099")

	assert.Nil(t, result)
	assert.Error(t, err)
	assert.True(t, errors.Is(err, ErrGroupNotFound), "expected ErrGroupNotFound, got: %v", err)
}

func TestGormDeletionRepository_DeleteGroupAndData_ProtectedGroup(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create the "everyone" group with the well-known built-in UUID
	everyoneGroup := &models.Group{
		InternalUUID: models.DBVarchar(validation.EveryonePseudoGroupUUID),
		Provider:     builtInProvider,
		GroupName:    "everyone",
	}
	require.NoError(t, tdb.DB.Create(everyoneGroup).Error)

	result, err := repo.DeleteGroupAndData(context.Background(), string(everyoneGroup.InternalUUID))

	assert.Nil(t, result)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "cannot delete built-in group")
}

func TestGormDeletionRepository_DeleteGroupAndData_CleansPermissions(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create group and user
	group := tdb.SeedGroup(t, "*", "test-group")
	user := tdb.SeedUser(t, "user@example.com", "google")

	// Create threat model owned by user
	tm := tdb.SeedThreatModel(t, string(user.InternalUUID), "User's TM")

	// Grant the group reader access
	groupUUID4 := string(group.InternalUUID)
	tdb.SeedThreatModelAccess(t, string(tm.ID), nil, &groupUUID4, "group", "reader")

	// Delete the group
	_, err := repo.DeleteGroupAndData(context.Background(), string(group.InternalUUID))
	require.NoError(t, err)

	// Verify the group's access record is cleaned up
	var count int64
	tdb.DB.Model(&models.ThreatModelAccess{}).
		Where("group_internal_uuid = ?", group.InternalUUID).
		Count(&count)
	assert.Equal(t, int64(0), count)

	// Verify threat model still exists (owned by user)
	var tmCount int64
	tdb.DB.Model(&models.ThreatModel{}).Where("id = ?", tm.ID).Count(&tmCount)
	assert.Equal(t, int64(1), tmCount)
}

func TestGormDeletionRepository_DeleteUserAndData_Transaction_Success(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create complex scenario with multiple TMs
	userToDelete := tdb.SeedUser(t, "delete@example.com", "google")

	// Create multiple threat models
	for range 3 {
		tdb.SeedThreatModel(t, string(userToDelete.InternalUUID), "TM")
	}

	// All should succeed in one transaction
	result, err := repo.DeleteUserAndData(context.Background(), "delete@example.com")
	require.NoError(t, err)

	assert.Equal(t, 3, result.ThreatModelsDeleted)

	// Verify all TMs are deleted
	var count int64
	tdb.DB.Model(&models.ThreatModel{}).Where("owner_internal_uuid = ?", userToDelete.InternalUUID).Count(&count)
	assert.Equal(t, int64(0), count)
}

func TestGormDeletionRepository_DeleteUserAndData_HandlesSurveyTemplates(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create user who created a survey template
	user := tdb.SeedUser(t, "template-creator@example.com", "google")
	tdb.SeedSurveyTemplate(t, string(user.InternalUUID))

	// Deleting the user should succeed (no FK constraint blocking)
	result, err := repo.DeleteUserAndData(context.Background(), "template-creator@example.com")
	require.NoError(t, err)
	assert.Equal(t, "template-creator@example.com", result.UserEmail)

	// Template should still exist with its created_by_internal_uuid intact
	var count int64
	tdb.DB.Model(&models.SurveyTemplate{}).Where("created_by_internal_uuid = ?", user.InternalUUID).Count(&count)
	assert.Equal(t, int64(1), count)
}

func TestGormDeletionRepository_DeleteUserAndData_NullifiesSurveyResponseOwner(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	user := tdb.SeedUser(t, "owner@example.com", "google")
	st := tdb.SeedSurveyTemplate(t, string(user.InternalUUID))
	sr := tdb.SeedSurveyResponse(t, string(st.ID), string(user.InternalUUID), false)

	_, err := repo.DeleteUserAndData(context.Background(), "owner@example.com")
	require.NoError(t, err)

	// Verify response still exists with NULL owner
	var response models.SurveyResponse
	err = tdb.DB.First(&response, "id = ?", sr.ID).Error
	require.NoError(t, err)
	assert.False(t, response.OwnerInternalUUID.Valid)
}

func TestGormDeletionRepository_DeleteUserAndData_NullifiesReviewedBy(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	owner := tdb.SeedUser(t, "owner@example.com", "google")
	reviewer := tdb.SeedUser(t, "reviewer@example.com", "google")
	st := tdb.SeedSurveyTemplate(t, string(owner.InternalUUID))
	sr := tdb.SeedSurveyResponse(t, string(st.ID), string(owner.InternalUUID), false)

	// Set the reviewer
	tdb.DB.Model(&models.SurveyResponse{}).Where("id = ?", sr.ID).
		Update("reviewed_by_internal_uuid", reviewer.InternalUUID)

	// Delete the reviewer
	_, err := repo.DeleteUserAndData(context.Background(), "reviewer@example.com")
	require.NoError(t, err)

	// Verify reviewed_by is NULL
	var response models.SurveyResponse
	err = tdb.DB.First(&response, "id = ?", sr.ID).Error
	require.NoError(t, err)
	assert.False(t, response.ReviewedByInternalUUID.Valid)
}

func TestGormDeletionRepository_DeleteUserAndData_DeletesSurveyResponseAccess(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	user := tdb.SeedUser(t, "grantee@example.com", "google")
	owner := tdb.SeedUser(t, "owner@example.com", "google")
	st := tdb.SeedSurveyTemplate(t, string(owner.InternalUUID))
	sr := tdb.SeedSurveyResponse(t, string(st.ID), string(owner.InternalUUID), false)

	// Grant user access as grantee
	granteeUUID5 := string(user.InternalUUID)
	tdb.SeedSurveyResponseAccess(t, string(sr.ID), &granteeUUID5, nil, "user", "reader")

	// Delete the grantee
	_, err := repo.DeleteUserAndData(context.Background(), "grantee@example.com")
	require.NoError(t, err)

	// Verify access record is deleted
	var count int64
	tdb.DB.Model(&models.SurveyResponseAccess{}).
		Where("user_internal_uuid = ?", user.InternalUUID).Count(&count)
	assert.Equal(t, int64(0), count)
}

func TestGormDeletionRepository_DeleteUserAndData_NullifiesGrantedBy(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	granter := tdb.SeedUser(t, "granter@example.com", "google")
	grantee := tdb.SeedUser(t, "grantee@example.com", "google")
	st := tdb.SeedSurveyTemplate(t, string(granter.InternalUUID))
	sr := tdb.SeedSurveyResponse(t, string(st.ID), string(granter.InternalUUID), false)

	// Create access record where granter granted access to grantee
	granteeUUIDStr := string(grantee.InternalUUID)
	granterUUIDStr := string(granter.InternalUUID)
	access := &models.SurveyResponseAccess{
		ID:                    models.DBVarchar(uuid.New().String()),
		SurveyResponseID:      sr.ID,
		UserInternalUUID:      models.NewNullableDBVarchar(&granteeUUIDStr),
		SubjectType:           "user",
		Role:                  "reader",
		GrantedByInternalUUID: models.NewNullableDBVarchar(&granterUUIDStr),
	}
	require.NoError(t, tdb.DB.Create(access).Error)

	// Delete the granter (not the grantee)
	_, err := repo.DeleteUserAndData(context.Background(), "granter@example.com")
	require.NoError(t, err)

	// Verify granted_by is NULL but access record still exists
	var updatedAccess models.SurveyResponseAccess
	err = tdb.DB.First(&updatedAccess, "id = ?", access.ID).Error
	require.NoError(t, err)
	assert.False(t, updatedAccess.GrantedByInternalUUID.Valid)
	assert.Equal(t, granteeUUIDStr, updatedAccess.UserInternalUUID.String)
}

func TestGormDeletionRepository_DeleteUserAndData_NullifiesTriageNoteAuthors(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	user := tdb.SeedUser(t, "author@example.com", "google")
	owner := tdb.SeedUser(t, "owner@example.com", "google")
	st := tdb.SeedSurveyTemplate(t, string(owner.InternalUUID))
	sr := tdb.SeedSurveyResponse(t, string(st.ID), string(owner.InternalUUID), false)
	note := tdb.SeedTriageNote(t, string(sr.ID), string(user.InternalUUID), string(user.InternalUUID))

	// Delete the author
	_, err := repo.DeleteUserAndData(context.Background(), "author@example.com")
	require.NoError(t, err)

	// Verify note content is preserved but author fields are NULL
	var updatedNote models.TriageNote
	err = tdb.DB.Where("survey_response_id = ? AND id = ?", sr.ID, note.ID).First(&updatedNote).Error
	require.NoError(t, err)
	assert.Equal(t, "Test content", string(updatedNote.Content))
	assert.False(t, updatedNote.CreatedByInternalUUID.Valid)
	assert.False(t, updatedNote.ModifiedByInternalUUID.Valid)
}

func TestGormDeletionRepository_DeleteUserAndData_EnsuresSecurityReviewersOnConfidentialResponses(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	user := tdb.SeedUser(t, "owner@example.com", "google")
	st := tdb.SeedSurveyTemplate(t, string(user.InternalUUID))
	sr := tdb.SeedSurveyResponse(t, string(st.ID), string(user.InternalUUID), true) // confidential

	// Verify no Security Reviewers access exists initially
	var countBefore int64
	tdb.DB.Model(&models.SurveyResponseAccess{}).
		Where("survey_response_id = ? AND subject_type = ? AND role = ?", sr.ID, "group", "owner").
		Count(&countBefore)
	assert.Equal(t, int64(0), countBefore)

	// Delete the owner
	_, err := repo.DeleteUserAndData(context.Background(), "owner@example.com")
	require.NoError(t, err)

	// Verify Security Reviewers group was added with owner role
	var countAfter int64
	tdb.DB.Model(&models.SurveyResponseAccess{}).
		Where("survey_response_id = ? AND subject_type = ? AND role = ?", sr.ID, "group", "owner").
		Count(&countAfter)
	assert.Equal(t, int64(1), countAfter)
}

func TestGormDeletionRepository_DeleteUserAndData_SkipsDuplicateSecurityReviewers(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	user := tdb.SeedUser(t, "owner@example.com", "google")
	st := tdb.SeedSurveyTemplate(t, string(user.InternalUUID))
	sr := tdb.SeedSurveyResponse(t, string(st.ID), string(user.InternalUUID), false) // non-confidential

	// Create Security Reviewers group with well-known UUID
	groupUUID := securityReviewersGroupUUID
	group := tdb.SeedGroup(t, builtInProvider, securityReviewersGroupName)

	// Update to use well-known UUID
	tdb.DB.Model(&models.Group{}).Where("internal_uuid = ?", group.InternalUUID).
		Update("internal_uuid", groupUUID)

	tdb.SeedSurveyResponseAccess(t, string(sr.ID), nil, &groupUUID, "group", "owner")

	// Delete the owner
	_, err := repo.DeleteUserAndData(context.Background(), "owner@example.com")
	require.NoError(t, err)

	// Verify no duplicate Security Reviewers access was created
	var count int64
	tdb.DB.Model(&models.SurveyResponseAccess{}).
		Where("survey_response_id = ? AND group_internal_uuid = ? AND subject_type = ?",
			sr.ID, groupUUID, "group").
		Count(&count)
	assert.Equal(t, int64(1), count)
}

func TestNewGormDeletionRepository(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	assert.NotNil(t, repo)
	assert.NotNil(t, repo.db)
	assert.NotNil(t, repo.logger)
}

func TestGormDeletionRepository_DeleteUserAndData_HardDeletesTombstonedTMs(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create user to delete
	userToDelete := tdb.SeedUser(t, "delete@example.com", "google")

	// Create alternate owner
	alternateOwner := tdb.SeedUser(t, "alternate@example.com", "google")

	// Create a tombstoned threat model owned by user to delete
	tombstonedTM := tdb.SeedThreatModel(t, string(userToDelete.InternalUUID), "Tombstoned TM")
	now := time.Now().UTC()
	tdb.DB.Model(tombstonedTM).Update("deleted_at", now)

	// Grant alternate owner "owner" role — should NOT prevent hard-delete of tombstone
	altOwnerUUID6 := string(alternateOwner.InternalUUID)
	tdb.SeedThreatModelAccess(t, string(tombstonedTM.ID), &altOwnerUUID6, nil, "user", "owner")

	// Create an active threat model that should be transferred
	activeTM := tdb.SeedThreatModel(t, string(userToDelete.InternalUUID), "Active TM")
	tdb.SeedThreatModelAccess(t, string(activeTM.ID), &altOwnerUUID6, nil, "user", "owner")

	result, err := repo.DeleteUserAndData(context.Background(), "delete@example.com")
	require.NoError(t, err)

	// Tombstoned TM should be deleted, active TM should be transferred
	assert.Equal(t, 1, result.ThreatModelsDeleted)
	assert.Equal(t, 1, result.ThreatModelsTransferred)

	// Verify tombstoned TM is gone (hard-deleted)
	var tombstoneCount int64
	tdb.DB.Model(&models.ThreatModel{}).Where("id = ?", tombstonedTM.ID).Count(&tombstoneCount)
	assert.Equal(t, int64(0), tombstoneCount)

	// Verify active TM was transferred to alternate owner
	var updatedTM models.ThreatModel
	err = tdb.DB.First(&updatedTM, "id = ?", activeTM.ID).Error
	require.NoError(t, err)
	assert.Equal(t, alternateOwner.InternalUUID, updatedTM.OwnerInternalUUID)
}

func TestGormDeletionRepository_DeleteGroupAndData_HardDeletesTombstonedTMs(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	// Create a group (not built-in)
	group := tdb.SeedGroup(t, "tmi", "test-group-"+uuid.New().String())

	// Create a user who is an owner of a threat model
	userOwner := tdb.SeedUser(t, "owner@example.com", "google")

	// Create a tombstoned threat model owned by the group
	tombstonedTM := tdb.SeedThreatModel(t, string(group.InternalUUID), "Tombstoned Group TM")
	now := time.Now().UTC()
	tdb.DB.Model(tombstonedTM).Update("deleted_at", now)
	// Even though there's a user owner, the tombstoned TM should be hard-deleted
	userOwnerUUID := string(userOwner.InternalUUID)
	tdb.SeedThreatModelAccess(t, string(tombstonedTM.ID), &userOwnerUUID, nil, "user", "owner")

	// Create an active threat model owned by the group, with a user owner — should be retained
	activeTM := tdb.SeedThreatModel(t, string(group.InternalUUID), "Active Group TM")
	tdb.SeedThreatModelAccess(t, string(activeTM.ID), &userOwnerUUID, nil, "user", "owner")

	result, err := repo.DeleteGroupAndData(context.Background(), string(group.InternalUUID))
	require.NoError(t, err)

	// Tombstoned TM should be deleted, active TM should be retained
	assert.Equal(t, 1, result.ThreatModelsDeleted)
	assert.Equal(t, 1, result.ThreatModelsRetained)

	// Verify tombstoned TM is gone
	var tombstoneCount int64
	tdb.DB.Model(&models.ThreatModel{}).Where("id = ?", tombstonedTM.ID).Count(&tombstoneCount)
	assert.Equal(t, int64(0), tombstoneCount)

	// Verify active TM still exists
	var activeCount int64
	tdb.DB.Model(&models.ThreatModel{}).Where("id = ?", activeTM.ID).Count(&activeCount)
	assert.Equal(t, int64(1), activeCount)
}

func TestGormDeletionRepository_DeleteUserAndData_CaseInsensitiveEmail(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormDeletionRepository(tdb.DB)

	user := tdb.SeedUser(t, "Alice.Mixed@Example.com", "google")

	result, err := repo.DeleteUserAndData(context.Background(), "alice.mixed@example.com")
	require.NoError(t, err)
	assert.Equal(t, "alice.mixed@example.com", result.UserEmail)

	var count int64
	tdb.DB.Model(&models.User{}).Where("internal_uuid = ?", user.InternalUUID).Count(&count)
	assert.Equal(t, int64(0), count)
}
