package auth

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

// TestStrictJSONBindForRevoke_FieldsMayShareAValue covers #1255: equal values
// were rejected as a "duplicate key", quoting the client secret back.
func TestStrictJSONBindForRevoke_FieldsMayShareAValue(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/oauth2/revoke",
		strings.NewReader(`{"token":"x","client_id":"same","client_secret":"same"}`))
	var req struct {
		Token        string `json:"token"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}

	assert.Empty(t, strictJSONBindForRevoke(c, &req))
	assert.Equal(t, "same", req.ClientSecret)
}
