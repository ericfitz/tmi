package api

import "github.com/gin-gonic/gin"

// Bound every buffered request before logging, normalization or authentication.
// Feedback has a smaller, route-specific ceiling.
const maxRequestBodyBytes int64 = 32 << 20

// feedbackBodyLimit bounds feedback request bodies. The largest schema-valid
// body is ~2.03 MB (a 2,000,000-char ASCII data-URL screenshot plus small
// fields); 2.5 MiB leaves headroom while rejecting multi-MB garbage before any
// middleware spends seconds parsing and regex-validating it (#959).
const feedbackBodyLimit int64 = 5 << 19 // 2.5 MiB

// bodySizeLimits maps "METHOD route" (gin FullPath) to a maximum body size.
// Only routes that document 413 belong here.
var bodySizeLimits = map[string]int64{
	"POST /threat_models/:threat_model_id/feedback": feedbackBodyLimit,
	"POST /usability_feedback":                      feedbackBodyLimit,
}

// rejectBodyTooLarge writes the documented 413 and stops the chain.
func rejectBodyTooLarge(c *gin.Context) {
	HandleRequestError(c, PayloadTooLargeError("request body exceeds the maximum size for this endpoint"))
	c.Abort()
}
