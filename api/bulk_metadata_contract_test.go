package api

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestBulkMetadataRequestContract(t *testing.T) {
	// The generated request aliases must accept the same arrays as the server.
	require.IsType(t, []Metadata{}, BulkUpsertTeamMetadataJSONRequestBody{})
	require.IsType(t, []Metadata{}, BulkUpsertProjectMetadataJSONRequestBody{})
	for _, entity := range []string{"team", "project"} {
		t.Run(entity, func(t *testing.T) {
			repo, _ := newMetadataBulkTestRepo(t)
			id := uuid.New()
			handler := NewGenericMetadataHandler(repo, entity, entity+"_id", nil)
			server := Server{teamMetadata: handler, projectMetadata: handler}
			for _, value := range []string{"first", "replacement"} {
				payload := []Metadata{{Key: "stage", Value: value}}
				c, w := CreateTestGinContextWithBody("PATCH", "/"+entity+"s/"+id.String()+"/metadata/bulk", "application/json", surveyLinkBody(t, payload))
				c.Params = gin.Params{{Key: entity + "_id", Value: id.String()}}
				TestUsers.Owner.SetContext(c)
				if entity == "team" {
					server.BulkUpsertTeamMetadata(c, id)
				} else {
					server.BulkUpsertProjectMetadata(c, id)
				}
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				got, err := repo.List(t.Context(), entity, id.String())
				require.NoError(t, err)
				require.Equal(t, payload, got)
			}
		})
	}
}
