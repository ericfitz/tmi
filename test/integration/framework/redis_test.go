package framework

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedisPassword(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("environment value when no file is named", func(t *testing.T) {
		t.Setenv("TEST_REDIS_PASSWORD_FILE", "")
		t.Setenv("TEST_REDIS_PASSWORD", "from-env")
		got, err := redisPassword()
		if err != nil || got != "from-env" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
	t.Run("file wins over the environment and a trailing newline is dropped", func(t *testing.T) {
		t.Setenv("TEST_REDIS_PASSWORD_FILE", write("pw", "from-file\n"))
		t.Setenv("TEST_REDIS_PASSWORD", "from-env")
		got, err := redisPassword()
		if err != nil || got != "from-file" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
	t.Run("missing file is an error, not an empty password", func(t *testing.T) {
		t.Setenv("TEST_REDIS_PASSWORD_FILE", filepath.Join(dir, "absent"))
		t.Setenv("TEST_REDIS_PASSWORD", "from-env")
		if got, err := redisPassword(); err == nil || got != "" {
			t.Fatalf("got %q, %v; want an error", got, err)
		}
	})
	t.Run("empty file is an error", func(t *testing.T) {
		t.Setenv("TEST_REDIS_PASSWORD_FILE", write("empty", "\n"))
		_, err := redisPassword()
		if err == nil || !strings.Contains(err.Error(), "is empty") {
			t.Fatalf("got %v; want an empty-file error", err)
		}
	})
}
