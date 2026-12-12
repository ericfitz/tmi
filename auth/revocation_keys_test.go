package auth

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRevocationDuplicateKeys(t *testing.T) {
	for _, body := range []string{
		`{"token":"private","client_id":"private"}`,
		`{"token":"token","client_id":"token"}`,
		`{"first":[{"token":"private"}],"token":"first"}`,
	} {
		require.Empty(t, detectDuplicateJSONKeys([]byte(body)))
	}
	for _, body := range []string{
		`{"token":"private","token":"other"}`,
		`{"token":[],"to\u006ben":{}}`,
		`{"private":null,"private":false}`,
	} {
		require.Equal(t, "Invalid JSON: duplicate key", detectDuplicateJSONKeys([]byte(body)))
	}
}
