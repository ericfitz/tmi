package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/ericfitz/tmi/api/models"
	authdb "github.com/ericfitz/tmi/auth/db"
	"github.com/ericfitz/tmi/internal/dberrors"
	"github.com/ericfitz/tmi/internal/slogging"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// teamAuthDB is the GORM database handle used for team authorization queries.
// Set during store initialization via InitializeGormStores.
var teamAuthDB *gorm.DB

// SetTeamAuthDB sets the GORM database handle for team authorization.
func SetTeamAuthDB(db *gorm.DB) {
	teamAuthDB = db
}

// IsTeamMemberOrAdmin checks if a user is a member of the specified team OR an administrator.
// Returns true if the user is authorized to access the team's resources.
func IsTeamMemberOrAdmin(ctx context.Context, teamID string, userInternalUUID string, c *gin.Context) (bool, error) {
	logger := slogging.Get()

	// Check administrator status first (fast path)
	if c != nil {
		isAdmin, err := IsUserAdministrator(c)
		if err != nil {
			logger.Debug("IsTeamMemberOrAdmin: admin check failed: %v", err)
		} else if isAdmin {
			return true, nil
		}
	}

	// Check team membership
	if teamAuthDB == nil {
		logger.Error("IsTeamMemberOrAdmin: teamAuthDB not initialized")
		return false, nil
	}

	var count int64
	result := teamAuthDB.WithContext(ctx).Model(&models.TeamMemberRecord{}).
		Where(ColumnMap(teamAuthDB.Name(), map[string]any{"team_id": teamID, "user_internal_uuid": userInternalUUID})).
		Count(&count)
	if result.Error != nil {
		logger.Error("IsTeamMemberOrAdmin: membership query failed: %v", result.Error)
		return false, result.Error
	}

	return count > 0, nil
}

// IsTeamOwnerOrAdmin checks if a user is the creator/owner of a team or an administrator.
// Used for operations that require owner-level access (e.g., delete).
func IsTeamOwnerOrAdmin(ctx context.Context, teamID string, userInternalUUID string, c *gin.Context) (bool, error) {
	logger := slogging.Get()

	// Check administrator status first (fast path)
	if c != nil {
		isAdmin, err := IsUserAdministrator(c)
		if err != nil {
			logger.Debug("IsTeamOwnerOrAdmin: admin check failed: %v", err)
		} else if isAdmin {
			return true, nil
		}
	}

	if teamAuthDB == nil {
		logger.Error("IsTeamOwnerOrAdmin: teamAuthDB not initialized")
		return false, nil
	}

	// Check if user is the team creator
	var team models.TeamRecord
	result := teamAuthDB.WithContext(ctx).
		Where(ColumnMap(teamAuthDB.Name(), map[string]any{"id": teamID})).
		First(&team)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return false, gorm.ErrRecordNotFound
		}
		logger.Error("IsTeamOwnerOrAdmin: team lookup failed: %v", result.Error)
		return false, result.Error
	}

	return string(team.CreatedByInternalUUID) == userInternalUUID, nil
}

// IsProjectTeamMemberOrAdmin checks if a user is a member of the team that owns the project, or an administrator.
func IsProjectTeamMemberOrAdmin(ctx context.Context, projectID string, userInternalUUID string, c *gin.Context) (bool, error) {
	logger := slogging.Get()

	// Check administrator status first (fast path)
	if c != nil {
		isAdmin, err := IsUserAdministrator(c)
		if err != nil {
			logger.Debug("IsProjectTeamMemberOrAdmin: admin check failed: %v", err)
		} else if isAdmin {
			return true, nil
		}
	}

	if teamAuthDB == nil {
		logger.Error("IsProjectTeamMemberOrAdmin: teamAuthDB not initialized")
		return false, nil
	}

	// Look up the project's team_id
	var project models.ProjectRecord
	result := teamAuthDB.WithContext(ctx).
		Where(ColumnMap(teamAuthDB.Name(), map[string]any{"id": projectID})).
		First(&project)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return false, gorm.ErrRecordNotFound
		}
		logger.Error("IsProjectTeamMemberOrAdmin: project lookup failed: %v", result.Error)
		return false, result.Error
	}

	// Check team membership
	return IsTeamMemberOrAdmin(ctx, string(project.TeamID), userInternalUUID, c)
}

// TeamExists reports whether a team row exists.
//
// Authorization alone cannot answer this: both IsTeamMemberOrAdmin and
// IsProjectTeamMemberOrAdmin return true for an administrator before ever
// looking the parent up, so an admin listing a sub-resource of a nonexistent
// team got 200 with an empty list while a regular user got 404 for the same
// URL (#609). Callers check existence first so both answers agree.
func TeamExists(ctx context.Context, teamID string) (bool, error) {
	if teamAuthDB == nil {
		return false, fmt.Errorf("database not initialized") //nolint:goerr113
	}
	var count int64
	// Retried without a transaction: ADB raises ORA-12519/12520 during autoscale
	// and Classify tags those transient, but nothing retried them here, so a
	// momentary listener hiccup surfaced to the caller as a 500 (#616 note 6).
	err := authdb.WithRetryableGormRead(ctx, authdb.DefaultRetryConfig(), func() error {
		result := teamAuthDB.WithContext(ctx).Model(&models.TeamRecord{}).
			Where(ColumnMap(teamAuthDB.Name(), map[string]any{"id": teamID})).
			Count(&count)
		if result.Error != nil {
			return dberrors.Classify(result.Error)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// GetProjectTeamID retrieves the team_id for a given project.
func GetProjectTeamID(ctx context.Context, projectID string) (string, error) {
	if teamAuthDB == nil {
		return "", fmt.Errorf("database not initialized") //nolint:goerr113
	}

	var project models.ProjectRecord
	// Retried for the same reason as TeamExists: transient ADB errors here
	// otherwise become a 500 on every project-note operation (#616 note 6).
	// gorm.ErrRecordNotFound is not retryable, so a genuinely missing project
	// still returns immediately and maps to 404.
	err := authdb.WithRetryableGormRead(ctx, authdb.DefaultRetryConfig(), func() error {
		result := teamAuthDB.WithContext(ctx).
			Where(ColumnMap(teamAuthDB.Name(), map[string]any{"id": projectID})).
			Select("team_id").
			First(&project)
		if result.Error != nil {
			return dberrors.Classify(result.Error)
		}
		return nil
	})
	if err != nil {
		return "", err
	}

	return string(project.TeamID), nil
}

// projectLinkForbidden is the single answer for a project link the caller may
// not make. A project that does not exist gets the same answer as one the
// caller cannot access, so the check is not an existence oracle.
func projectLinkForbidden() *RequestError {
	return ForbiddenError("project_id must reference a project whose team you belong to")
}

// CanLinkProject reports whether the caller may link a resource to projectID:
// the same rule as every /projects/* route (a member of the project's team, or
// an administrator). A missing project, or a request with no internal user
// UUID, is false; only a database failure is an error. The project is looked
// up before the administrator check (which IsProjectTeamMemberOrAdmin runs
// first), so a missing project is refused for administrators too, instead of
// reaching the write and failing on the foreign key.
func CanLinkProject(c *gin.Context, projectID uuid.UUID) (bool, error) {
	userUUID := c.GetString("userInternalUUID")
	if userUUID == "" {
		return false, nil
	}
	ctx := c.Request.Context()
	teamID, err := GetProjectTeamID(ctx, projectID.String())
	if errors.Is(err, dberrors.ErrNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, dberrors.Classify(err)
	}
	ok, err := IsTeamMemberOrAdmin(ctx, teamID, userUUID, c)
	if err != nil {
		return false, dberrors.Classify(err)
	}
	return ok, nil
}

// ValidateProjectLink is the one check every write path that sets a
// project_id runs: threat model POST/PUT/PATCH and survey response intake
// POST/PUT/PATCH and triage PATCH. Clearing the link (requested nil) and
// keeping the stored value need no project access, so a writer who is not on
// the project's team can still edit a resource someone else linked. Any other
// value requires CanLinkProject; otherwise the result is a 403.
func ValidateProjectLink(c *gin.Context, requested, stored *uuid.UUID) error {
	if requested == nil {
		return nil
	}
	if stored != nil && *stored == *requested {
		return nil
	}
	ok, err := CanLinkProject(c, *requested)
	if err != nil {
		return StoreErrorToRequestError(err, "Project not found", "Failed to check project access")
	}
	if !ok {
		return projectLinkForbidden()
	}
	return nil
}
