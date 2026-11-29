package httpadapter

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const defaultLoginRateLimitPerMinute = 5

type loginRateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	buckets map[string]loginBucket
	maxKeys int
}

type loginBucket struct {
	started time.Time
	count   int
}

func newLoginRateLimiter(limit int) *loginRateLimiter {
	return newRateLimiter(limit, defaultLoginRateLimitPerMinute)
}

func newRateLimiter(limit, fallback int) *loginRateLimiter {
	if limit <= 0 {
		limit = fallback
	}
	return &loginRateLimiter{limit: limit, window: time.Minute, buckets: make(map[string]loginBucket), maxKeys: 10000}
}

func (l *loginRateLimiter) Allow(key string) (bool, time.Duration) {
	now := time.Now()
	key = strings.TrimSpace(key)
	if key == "" {
		key = "unknown"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) >= l.maxKeys {
		for bucketKey, bucket := range l.buckets {
			if now.Sub(bucket.started) >= l.window {
				delete(l.buckets, bucketKey)
			}
		}
	}
	bucket, ok := l.buckets[key]
	if !ok || now.Sub(bucket.started) >= l.window {
		l.buckets[key] = loginBucket{started: now, count: 1}
		return true, 0
	}
	if bucket.count >= l.limit {
		remaining := l.window - now.Sub(bucket.started)
		if remaining < time.Second {
			remaining = time.Second
		}
		return false, remaining
	}
	bucket.count++
	l.buckets[key] = bucket
	return true, 0
}

func loginClientKey(r *http.Request) string {
	remote := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return host
	}
	if remote != "" {
		return remote
	}
	return "unknown"
}
