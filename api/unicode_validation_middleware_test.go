package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"
)

func TestUnicodeNormalizationMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("valid UTF-8 content passes", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		body := `{"name": "test", "description": "valid UTF-8"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	// The middleware used to scan only the raw body text, where a \uXXXX escape
	// is plain ASCII -- so every check it performs could be evaded by escaping
	// the character instead of emitting it literally. Verified against a running
	// server: the literal form was rejected 400 while the escaped form created a
	// team whose stored name contained U+200B.
	//
	// The bodies below carry the escape as six ASCII bytes; the JSON decoder
	// turns it into the real character. Writing the character literally here
	// would exercise the check that already worked.
	t.Run("rejects problematic Unicode written as a JSON escape", func(t *testing.T) {
		cases := []struct{ name, body string }{
			{"zero-width space in a value", "{\"name\": \"Team\\u200bName\"}"},
			{"zero-width space in a key", "{\"responsib\\u200ble_parties\": []}"},
			{"BOM in a value", "{\"name\": \"Team\\ufeffName\"}"},
			{"RLM in a value", "{\"name\": \"Team\\u200fName\"}"},
			{"nested in an array of objects", "{\"items\": [{\"na\\u200bme\": \"x\"}]}"},
			{"nested in an object value", "{\"outer\": {\"inner\": \"a\\u200bb\"}}"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				router := gin.New()
				router.Use(UnicodeNormalizationMiddleware())
				router.POST("/test", func(c *gin.Context) {
					c.JSON(http.StatusOK, gin.H{"status": "ok"})
				})

				req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(tc.body))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)

				assert.Equal(t, http.StatusBadRequest, w.Code,
					"escaped form must be rejected just like the literal one")
			})
		}
	})

	// A body that does not parse must still reach the handler, so ordinary
	// request validation produces the error rather than this middleware.
	t.Run("malformed JSON is left to normal validation", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(`{"name": "unterminated`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	// Escaped characters that are not problematic must still pass, so the deep
	// scan does not start rejecting ordinary international text.
	t.Run("benign escapes still pass", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		// Accented Latin, CJK, and an emoji, all written as escapes.
		body := "{\"name\": \"caf\\u00e9 \\u6771\\u4eac \\ud83d\\ude80\"}"
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("GET requests bypass validation", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.GET("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("GET", "/test", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("DELETE requests bypass validation", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.DELETE("/test", func(c *gin.Context) {
			c.JSON(http.StatusNoContent, nil)
		})

		req := httptest.NewRequest("DELETE", "/test", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNoContent, w.Code)
	})

	t.Run("non-JSON content-type bypasses validation", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		body := "key=value"
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("zero-width space rejected", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		// Use actual Unicode character, not JSON escape sequence
		body := `{"name": "test` + "\u200B" + `value"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "unsupported Unicode")
	})

	t.Run("zero-width non-joiner between Latin chars rejected", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		body := `{"name": "test` + "\u200C" + `value"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("zero-width joiner between Latin chars rejected", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		body := `{"name": "test` + "\u200D" + `value"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("ZWNJ between Indic characters allowed", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		// Devanagari ka + ZWNJ + kha — legitimate Indic text
		body := `{"name": "` + "\u0915\u200C\u0916" + `"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("ZWJ in emoji sequence allowed", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		// Man + ZWJ + Woman emoji sequence
		body := `{"name": "family: ` + "\U0001F468\u200D\U0001F469" + `"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("NFD decomposed text normalized before validation", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		// Vietnamese ế in NFD: e + combining circumflex + combining acute (2 combining marks)
		body := `{"name": "Vi` + "\u1EC7" + `t Nam"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("BOM rejected", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		body := "\uFEFF" + `{"name": "test"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("bidirectional override characters rejected", func(t *testing.T) {
		testCases := []struct {
			name string
			char string
		}{
			{"LRE", "\u202A"},
			{"RLE", "\u202B"},
			{"PDF", "\u202C"},
			{"LRO", "\u202D"},
			{"RLO", "\u202E"},
			{"LRI", "\u2066"},
			{"RLI", "\u2067"},
			{"FSI", "\u2068"},
			{"PDI", "\u2069"},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				router := gin.New()
				router.Use(UnicodeNormalizationMiddleware())
				router.POST("/test", func(c *gin.Context) {
					c.JSON(http.StatusOK, gin.H{"status": "ok"})
				})

				body := `{"name": "test` + tc.char + `value"}`
				req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)

				assert.Equal(t, http.StatusBadRequest, w.Code, "Character %s should be rejected", tc.name)
			})
		}
	})

	t.Run("Hangul filler rejected", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		body := `{"name": "test` + "\u3164" + `value"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("single combining diacritical mark allowed", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		// Single combining mark (e.g., accent) is legitimate
		body := `{"name": "test` + "\u0300" + `value"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("excessive combining diacritical marks rejected (Zalgo)", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		// Zalgo-style text with 4+ consecutive combining marks
		body := `{"name": "test` + "\u0300\u0301\u0302\u0303" + `value"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("null byte rejected", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		body := `{"name": "test` + "\x00" + `value"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("valid whitespace characters allowed", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		// Standard whitespace should be allowed
		body := "{\n\t\"name\": \"test\",\r\n\t\"value\": \"ok\"\n}"
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("NFC normalization applied", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())

		router.POST("/test", func(c *gin.Context) {
			_, _ = c.GetRawData()
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		// NFD form: 'é' as e + combining acute accent
		body := `{"name": "cafe\u0301"}`
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		// The combining character should have been normalized to precomposed form
		// Note: This test verifies the middleware runs, actual NFC normalization
		// converts 'e' + '\u0301' to 'é' (\u00e9)
	})

	t.Run("combining mark after JSON escape does not corrupt JSON syntax", func(t *testing.T) {
		cases := []struct {
			name        string
			contentType string
			body        string
			wantField   string
		}{
			{
				name:        "newline escape followed by literal combining tilde",
				contentType: "application/json",
				body:        `{"text": "a\n` + "\u0303" + `b"}`,
				wantField:   "a\n\u0303b",
			},
			{
				name:        "newline escape followed by literal combining acute",
				contentType: "application/json",
				body:        `{"text": "a\n` + "\u0301" + `b"}`,
				wantField:   "a\n\u0301b",
			},
			{
				name:        "newline escape followed by literal combining cedilla",
				contentType: "application/json",
				body:        `{"text": "a\n` + "\u0327" + `b"}`,
				wantField:   "a\n\u0327b",
			},
			{
				name:        "carriage return escape followed by literal combining acute",
				contentType: "application/json",
				body:        `{"text": "a\r` + "\u0301" + `b"}`,
				wantField:   "a\r\u0301b",
			},
			{
				name:        "tab escape followed by literal combining cedilla",
				contentType: "application/json",
				body:        `{"text": "a\t` + "\u0327" + `b"}`,
				wantField:   "a\t\u0327b",
			},
			{
				name:        "unicode escape ending in hex letter followed by literal combining tilde",
				contentType: "application/json",
				body:        `{"text": "a\u000a` + "\u0303" + `b"}`,
				wantField:   "a\n\u0303b",
			},
			{
				name:        "escaped letter n followed by literal combining tilde composes to ñ",
				contentType: "application/json",
				body:        `{"text": "a\u006e` + "\u0303" + `b"}`,
				wantField:   "a\u00f1b",
			},
			{
				name:        "newline plus combining mark alongside decomposed text in same string",
				contentType: "application/json",
				body:        `{"text": "a\n` + "\u0303cafe\u0301" + `"}`,
				wantField:   "a\n\u0303caf\u00e9",
			},
			{
				name:        "escaped combining acute composes to precomposed é",
				contentType: "application/json",
				body:        `{"text": "cafe\u0301"}`,
				wantField:   "caf\u00e9",
			},
			{
				name:        "escaped backslash before n plus combining tilde composes literal n",
				contentType: "application/json",
				body:        `{"text": "a\\n` + "\u0303" + `b"}`,
				wantField:   "a\\\u00f1b",
			},
			{
				name:        "html characters stay unescaped when NFC re-encodes string",
				contentType: "application/json",
				body:        `{"text": "<b>cafe\u0301</b>"}`,
				wantField:   "<b>caf\u00e9</b>",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				router := gin.New()
				router.Use(UnicodeNormalizationMiddleware())
				router.Use(StrictJSONValidationMiddleware())

				var got struct {
					Text string `json:"text"`
				}
				var rawSeen string
				router.POST("/test", func(c *gin.Context) {
					b, err := io.ReadAll(c.Request.Body)
					require.NoError(t, err)
					rawSeen = string(b)
					require.NoError(t, json.Unmarshal(b, &got))
					c.JSON(http.StatusOK, gin.H{"status": "ok"})
				})

				req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(tc.body))
				req.Header.Set("Content-Type", tc.contentType)
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)

				require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
				assert.Equal(t, tc.wantField, got.Text)
				assert.Equal(t, norm.NFC.String(got.Text), got.Text, "decoded text must be in NFC form")
				if tc.wantField == "<b>caf\u00e9</b>" {
					assert.Contains(t, rawSeen, `"<b>caf`+"\u00e9"+`</b>"`)
				}
			})
		}
	})

	t.Run("json patch with combining mark after newline passes and normalizes", func(t *testing.T) {
		router := gin.New()
		router.Use(UnicodeNormalizationMiddleware())
		router.Use(StrictJSONValidationMiddleware())

		var ops []map[string]any
		router.PATCH("/test", func(c *gin.Context) {
			b, err := io.ReadAll(c.Request.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(b, &ops))
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		body := `[{"op":"replace","path":"/name","value":"a\n` + "\u0303cafe\u0301" + `"}]`
		req := httptest.NewRequest("PATCH", "/test", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json-patch+json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
		require.Len(t, ops, 1)
		assert.Equal(t, "a\n\u0303caf\u00e9", ops[0]["value"])
	})

	t.Run("preserves strict JSON checks, numeric precision, and problematic Unicode rejection", func(t *testing.T) {
		t.Run("duplicate keys still rejected by StrictJSONValidationMiddleware", func(t *testing.T) {
			router := gin.New()
			router.Use(UnicodeNormalizationMiddleware())
			router.Use(StrictJSONValidationMiddleware())
			router.POST("/test", func(c *gin.Context) { c.Status(http.StatusOK) })

			for _, body := range []string{
				`{"name":"a","name":"b"}`,
				`{"caf` + "\u00e9" + `":"a","cafe` + "\u0301" + `":"b"}`,
			} {
				req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				assert.Equal(t, http.StatusBadRequest, w.Code, "body=%s", body)
			}
		})

		t.Run("problematic Unicode in shadowed duplicate key still rejected", func(t *testing.T) {
			router := gin.New()
			router.Use(UnicodeNormalizationMiddleware())
			router.POST("/test", func(c *gin.Context) { c.Status(http.StatusOK) })

			req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(`{"name":"bad\u200b","name":"good"}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code)
		})

		t.Run("zalgo and zero-width after newline escape still rejected", func(t *testing.T) {
			router := gin.New()
			router.Use(UnicodeNormalizationMiddleware())
			router.POST("/test", func(c *gin.Context) { c.Status(http.StatusOK) })

			for _, body := range []string{
				`{"text":"a\n` + "\u0300\u0301\u0302\u0303" + `b"}`,
				`{"text":"a\n` + "\u0303" + `\u200bb"}`,
				`{"text":"a\u0000b"}`,
			} {
				req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				assert.Equal(t, http.StatusBadRequest, w.Code, "body=%s", body)
			}
		})

		t.Run("trailing garbage still rejected by StrictJSONValidationMiddleware", func(t *testing.T) {
			router := gin.New()
			router.Use(UnicodeNormalizationMiddleware())
			router.Use(StrictJSONValidationMiddleware())
			router.POST("/test", func(c *gin.Context) { c.Status(http.StatusOK) })

			body := `{"text":"a\n` + "\u0303" + `b"}trailing`
			req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code)
		})

		t.Run("large integers preserved verbatim alongside NFC normalization", func(t *testing.T) {
			router := gin.New()
			router.Use(UnicodeNormalizationMiddleware())
			router.Use(StrictJSONValidationMiddleware())

			var rawBody string
			router.POST("/test", func(c *gin.Context) {
				b, err := io.ReadAll(c.Request.Body)
				require.NoError(t, err)
				rawBody = string(b)
				c.Status(http.StatusOK)
			})

			body := `{"id": 9007199254740993, "text": "cafe` + "\u0301" + `"}`
			req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code)
			assert.Contains(t, rawBody, "9007199254740993")
			assert.Contains(t, rawBody, "caf\u00e9")
		})
	})
}

func TestHasProblematicUnicode(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{"empty string", "", false},
		{"plain ASCII", "hello world", false},
		{"normal UTF-8", "café résumé", false},
		{"emoji", "Hello 👋 World", false},
		{"zero width space", "test\u200Bvalue", true},
		{"ZWNJ between Latin chars", "test\u200Cvalue", true},
		{"ZWJ between Latin chars", "test\u200Dvalue", true},
		{"ZWNJ between Indic chars", "\u0915\u200C\u0916", false},
		{"ZWJ between emoji", "\U0001F468\u200D\U0001F469", false},
		{"LRM", "test\u200Evalue", true},
		{"RLM", "test\u200Fvalue", true},
		{"BOM", "\uFEFFtest", true},
		{"LRE override", "test\u202Avalue", true},
		{"RLE override", "test\u202Bvalue", true},
		{"LRO override", "test\u202Dvalue", true},
		{"RLO override", "test\u202Evalue", true},
		{"Hangul filler", "test\u3164value", true},
		{"single combining diacritical", "test\u0300value", false},
		{"two combining diacriticals", "test\u0300\u0301value", false},
		{"three combining diacriticals", "test\u0300\u0301\u0302value", false},
		{"four combining diacriticals (Zalgo)", "test\u0300\u0301\u0302\u0303value", true},
		{"null byte", "test\x00value", true},
		{"newline", "test\nvalue", false},
		{"tab", "test\tvalue", false},
		{"carriage return", "test\rvalue", false},
		{"CJK characters", "テスト", false},
		{"Hindi text", "\u0928\u092E\u0938\u094D\u0924\u0947", false},
		{"precomposed Vietnamese", "Vi\u1EC7t Nam", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := hasProblematicUnicode(tc.input)
			assert.Equal(t, tc.expected, result, "hasProblematicUnicode(%q) should be %v", tc.input, tc.expected)
		})
	}
}

// TestContentTypeValidationMiddleware_Charset verifies that JSON bodies
// declaring a non-UTF-8 charset are rejected with 415 (issue #1228).
func TestContentTypeValidationMiddleware_Charset(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name        string
		method      string
		contentType string
		want        int
	}{
		{"utf-7 rejected", "POST", "application/json; charset=UTF-7", http.StatusUnsupportedMediaType},
		{"iso-8859-1 rejected", "POST", "application/json; charset=ISO-8859-1", http.StatusUnsupportedMediaType},
		{"utf-16 rejected", "POST", "application/json;charset=utf-16", http.StatusUnsupportedMediaType},
		{"empty charset rejected", "POST", "application/json; charset=", http.StatusUnsupportedMediaType},
		{"lowercase utf-8 accepted", "POST", "application/json; charset=utf-8", http.StatusOK},
		{"uppercase UTF-8 accepted", "POST", "application/json; charset=UTF-8", http.StatusOK},
		{"quoted utf-8 accepted", "POST", `application/json; charset="utf-8"`, http.StatusOK},
		{"quoted utf-7 rejected", "POST", `application/json; charset="utf-7"`, http.StatusUnsupportedMediaType},
		{"no charset accepted", "POST", "application/json", http.StatusOK},
		{"other params accepted", "POST", "application/json; foo=bar", http.StatusOK},
		{"malformed params rejected", "POST", "application/json; charset", http.StatusUnsupportedMediaType},
		{"malformed params rejected 2", "POST", "application/json; ;;=", http.StatusUnsupportedMediaType},
		{"json-patch utf-7 rejected", "PATCH", "application/json-patch+json; charset=UTF-7", http.StatusUnsupportedMediaType},
		{"json-patch utf-8 accepted", "PATCH", "application/json-patch+json; charset=utf-8", http.StatusOK},
		{"json-patch no charset accepted", "PATCH", "application/json-patch+json", http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			router.Use(ContentTypeValidationMiddleware())
			router.Handle(tc.method, "/test", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })

			req := httptest.NewRequest(tc.method, "/test", bytes.NewBufferString(`{"key":"value"}`))
			req.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			assert.Equal(t, tc.want, w.Code)
		})
	}
}

func TestContentTypeValidationMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("accepts application/json", func(t *testing.T) {
		router := gin.New()
		router.Use(ContentTypeValidationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(`{"key":"value"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("accepts application/json with charset", func(t *testing.T) {
		router := gin.New()
		router.Use(ContentTypeValidationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(`{"key":"value"}`))
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("accepts application/json-patch+json", func(t *testing.T) {
		router := gin.New()
		router.Use(ContentTypeValidationMiddleware())
		router.PATCH("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("PATCH", "/test", bytes.NewBufferString(`[{"op":"replace"}]`))
		req.Header.Set("Content-Type", "application/json-patch+json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("accepts application/x-www-form-urlencoded on form endpoint", func(t *testing.T) {
		// Use a path that accepts form-urlencoded per the OpenAPI spec
		router := gin.New()
		router.Use(ContentTypeValidationMiddleware())
		router.POST("/oauth2/token", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("POST", "/oauth2/token", bytes.NewBufferString("key=value"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("rejects application/x-www-form-urlencoded on JSON-only endpoint", func(t *testing.T) {
		// Use a path that only accepts application/json per the OpenAPI spec
		router := gin.New()
		router.Use(ContentTypeValidationMiddleware())
		router.POST("/threat_models", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("POST", "/threat_models", bytes.NewBufferString("key=value"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnsupportedMediaType, w.Code)
	})

	t.Run("GET requests bypass validation", func(t *testing.T) {
		router := gin.New()
		router.Use(ContentTypeValidationMiddleware())
		router.GET("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("GET", "/test", nil)
		// No Content-Type header
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("empty body without Content-Type allowed", func(t *testing.T) {
		router := gin.New()
		router.Use(ContentTypeValidationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("POST", "/test", nil)
		req.ContentLength = 0
		// No Content-Type header
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("rejects request with body but no Content-Type", func(t *testing.T) {
		router := gin.New()
		router.Use(ContentTypeValidationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(`{"key":"value"}`))
		// No Content-Type header but has body
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "Content-Type header is required")
	})

	t.Run("rejects unsupported Content-Type", func(t *testing.T) {
		router := gin.New()
		router.Use(ContentTypeValidationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString("<xml></xml>"))
		req.Header.Set("Content-Type", "application/xml")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnsupportedMediaType, w.Code)
		assert.Contains(t, w.Body.String(), "unsupported_media_type")
	})
}

func TestDuplicateHeaderValidationMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("single headers pass", func(t *testing.T) {
		router := gin.New()
		router.Use(DuplicateHeaderValidationMiddleware())
		router.GET("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("GET", "/test", nil)
		req.Header.Set("Authorization", "Bearer token")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("duplicate Authorization header rejected", func(t *testing.T) {
		router := gin.New()
		router.Use(DuplicateHeaderValidationMiddleware())
		router.GET("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("GET", "/test", nil)
		req.Header.Add("Authorization", "Bearer token1")
		req.Header.Add("Authorization", "Bearer token2")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "duplicate_header")
		assert.Contains(t, w.Body.String(), "Authorization")
	})

	t.Run("duplicate Content-Type header rejected", func(t *testing.T) {
		router := gin.New()
		router.Use(DuplicateHeaderValidationMiddleware())
		router.POST("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString("body"))
		req.Header.Add("Content-Type", "application/json")
		req.Header.Add("Content-Type", "text/plain")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "Content-Type")
	})

	t.Run("non-critical duplicate headers allowed", func(t *testing.T) {
		router := gin.New()
		router.Use(DuplicateHeaderValidationMiddleware())
		router.GET("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("GET", "/test", nil)
		req.Header.Add("Accept", "application/json")
		req.Header.Add("Accept", "text/html")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})
}

func TestAcceptLanguageMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("sets default language when not specified", func(t *testing.T) {
		router := gin.New()
		router.Use(AcceptLanguageMiddleware())
		router.GET("/test", func(c *gin.Context) {
			lang, _ := c.Get("language")
			c.JSON(http.StatusOK, gin.H{"language": lang})
		})

		req := httptest.NewRequest("GET", "/test", nil)
		// No Accept-Language header
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `"language":"en"`)
	})

	t.Run("parses first language preference", func(t *testing.T) {
		router := gin.New()
		router.Use(AcceptLanguageMiddleware())
		router.GET("/test", func(c *gin.Context) {
			lang, _ := c.Get("language")
			c.JSON(http.StatusOK, gin.H{"language": lang})
		})

		req := httptest.NewRequest("GET", "/test", nil)
		req.Header.Set("Accept-Language", "fr-FR, en-US;q=0.9, en;q=0.8")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `"language":"fr-FR"`)
	})

	t.Run("handles simple language code", func(t *testing.T) {
		router := gin.New()
		router.Use(AcceptLanguageMiddleware())
		router.GET("/test", func(c *gin.Context) {
			lang, _ := c.Get("language")
			c.JSON(http.StatusOK, gin.H{"language": lang})
		})

		req := httptest.NewRequest("GET", "/test", nil)
		req.Header.Set("Accept-Language", "de")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `"language":"de"`)
	})

	t.Run("never fails requests due to language", func(t *testing.T) {
		router := gin.New()
		router.Use(AcceptLanguageMiddleware())
		router.GET("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})

		req := httptest.NewRequest("GET", "/test", nil)
		req.Header.Set("Accept-Language", "invalid")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})
}

func TestIsLikelyRequiredField(t *testing.T) {
	tests := []struct {
		fieldName string
		expected  bool
	}{
		{"name", true},
		{"title", true},
		{"id", true},
		{"type", true},
		{"email", true},
		{"description", false},
		{"optional", false},
		{"value", false},
		{"NAME", false}, // Case sensitive
		{"Name", false},
	}

	for _, tc := range tests {
		t.Run(tc.fieldName, func(t *testing.T) {
			result := isLikelyRequiredField(tc.fieldName)
			assert.Equal(t, tc.expected, result, "isLikelyRequiredField(%q) should be %v", tc.fieldName, tc.expected)
		})
	}
}

func TestUnicodeValidationCodeByRouteClass(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		path string
		code string
	}{
		{"/oauth2/token", "invalid_request"},
		{"/saml/acs", "invalid_request"},
		{"/threat_models", "invalid_input"},
		{"/oauth2/providers", "invalid_input"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			router := gin.New()
			router.Use(UnicodeNormalizationMiddleware())
			router.POST(tc.path, func(c *gin.Context) { c.Status(http.StatusOK) })

			// zero-width space in the body is rejected by the middleware
			req := httptest.NewRequest("POST", tc.path, bytes.NewBufferString("{\"name\":\"a\u200bb\"}"))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			require.Equal(t, http.StatusBadRequest, w.Code)
			var body Error
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tc.code, string(body.Error))
			assert.NotEmpty(t, body.ErrorDescription)
		})
	}
}
