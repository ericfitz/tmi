package framework

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ericfitz/tmi/internal/tlsconfig"
	"github.com/redis/go-redis/v9"
)

// ClearRateLimits clears all rate limit keys from Redis.
// Tests run against the isolated test server's Redis logical DB (TEST_REDIS_DB,
// default 0). dev uses DB 0; the test path sets TEST_REDIS_DB=1 so dev and test
// never share a keyspace (#477).
// Errors are intentionally ignored — if Redis is unavailable, tests may hit rate limits.
func ClearRateLimits() error {
	ctx := context.Background()

	opts, err := RedisOptions()
	if err != nil {
		return err
	}
	client := redis.NewClient(opts)
	clearRateLimitKeys(ctx, client)
	client.Close()

	return nil
}

// RedisOptions returns client options for the harness Redis: TEST_REDIS_HOST/
// PORT/DB, TEST_REDIS_PASSWORD or TEST_REDIS_PASSWORD_FILE, and CA-pinned TLS when TEST_REDIS_TLS_CA_FILE
// is set (scripts/run-integration-tests.py sets them). Without the CA
// variable it is a plaintext client, for a developer pointing the tests at an
// ad-hoc Redis.
func RedisOptions() (*redis.Options, error) {
	host := getEnvOrDefault("TEST_REDIS_HOST", "localhost")
	password, err := redisPassword()
	if err != nil {
		return nil, err
	}
	opts := &redis.Options{
		Addr:     fmt.Sprintf("%s:%s", host, getEnvOrDefault("TEST_REDIS_PORT", "6379")),
		Password: password,
		DB:       TestRedisDB(),
	}
	if ca := os.Getenv("TEST_REDIS_TLS_CA_FILE"); ca != "" {
		tlsCfg, err := tlsconfig.Load(ca, "", "")
		if err != nil {
			return nil, fmt.Errorf("harness redis tls: %w", err)
		}
		// The certificate names the host by default. TEST_REDIS_TLS_SERVER_NAME
		// overrides that for a Redis reached under another name, such as the
		// dev cluster's Redis through a localhost port-forward (#1358).
		tlsCfg.ServerName = getEnvOrDefault("TEST_REDIS_TLS_SERVER_NAME", host)
		opts.TLSConfig = tlsCfg
	}
	return opts, nil
}

// redisPassword returns the harness Redis password: the content of the file
// named by TEST_REDIS_PASSWORD_FILE when that is set (the oci target, where
// the password is the dev cluster's and must not travel in the environment),
// otherwise TEST_REDIS_PASSWORD. A named file that is unreadable or empty is
// an error, never a silent fall back to no password.
func redisPassword() (string, error) {
	path := os.Getenv("TEST_REDIS_PASSWORD_FILE")
	if path == "" {
		return os.Getenv("TEST_REDIS_PASSWORD"), nil
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- path set by the test runner
	if err != nil {
		return "", fmt.Errorf("TEST_REDIS_PASSWORD_FILE: %w", err)
	}
	password := strings.TrimRight(string(raw), "\r\n")
	if password == "" {
		return "", fmt.Errorf("TEST_REDIS_PASSWORD_FILE %s is empty", path)
	}
	return password, nil
}

// RequireHarnessRedis returns options for the harness Redis after proving it
// answers an authenticated PING, and fails the test at once with the settings
// to fix when it does not. Tests that write to or reconfigure the Redis the
// server uses call it first, so a missing prerequisite is reported as such and
// not as a later, unrelated-looking assertion (#1358).
func RequireHarnessRedis(t *testing.T) *redis.Options {
	t.Helper()
	opts, err := RedisOptions()
	if err != nil {
		t.Fatalf("harness Redis prerequisite: %v", err)
	}
	client := redis.NewClient(opts)
	defer func() { _ = client.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatalf("harness Redis prerequisite: no authenticated PING from %s (TLS: %t, password set: %t): %v\n"+
			"This test needs the Redis the server under test uses. Run it through make test-integration or "+
			"make test-integration-oci, which set TEST_REDIS_HOST, TEST_REDIS_PORT, TEST_REDIS_TLS_CA_FILE, "+
			"TEST_REDIS_PASSWORD or TEST_REDIS_PASSWORD_FILE, and (oci) TEST_REDIS_TLS_SERVER_NAME.",
			opts.Addr, opts.TLSConfig != nil, opts.Password != "", err)
	}
	return opts
}

// TestRedisDB returns the Redis logical DB index for integration tests from
// TEST_REDIS_DB, defaulting to 0 (the dev keyspace) for backward compatibility.
// The test runner sets TEST_REDIS_DB=1 so dev and test never share a keyspace (#477).
func TestRedisDB() int {
	if v := os.Getenv("TEST_REDIS_DB"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return 0
}

func clearRateLimitKeys(ctx context.Context, client *redis.Client) {
	patterns := []string{
		"auth:ratelimit:*",    // OAuth auth flow rate limits
		"ip:ratelimit:*",      // IP-based rate limits
		"webhook:ratelimit:*", // Webhook subscription CRUD rate limits
		"addon:ratelimit:*",   // Addon invocation rate limits
		"addon:dedup:*",       // Addon deduplication keys
		"api:ratelimit:*",     // API rate limits
	}
	for _, pattern := range patterns {
		iter := client.Scan(ctx, 0, pattern, 100).Iterator()
		for key := range iter.Vals(ctx) {
			client.Del(ctx, key)
		}
	}
}
