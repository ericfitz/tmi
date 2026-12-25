package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDetectDuplicateJSONKeys(t *testing.T) {
	const duplicate = "Invalid JSON: duplicate key"
	for name, tc := range map[string]struct{ body, want string }{
		"two fields share a value (#1255)": {`{"token":"x","client_id":"same","client_secret":"same"}`, ""},
		"value equals a later key":         {`{"token":"client_id","client_id":"a"}`, ""},
		"key repeated inside a value":      {`{"token":{"token":1},"client_id":["token","token"]}`, ""},
		"duplicate key":                    {`{"token":"s3cret","token":"s3cret"}`, duplicate},
		"duplicate after a nested value":   {`{"token":{"a":[1]},"client_id":"a","token":"b"}`, duplicate},
		"not an object":                    {`["token","token"]`, ""},
		"malformed":                        {`{"token":`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, detectDuplicateJSONKeys([]byte(tc.body)))
		})
	}
}
