package middleware

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// AuthThrottle limits password guessing on the public auth endpoints. Each
// client IP may fail (4xx other than 429) at most maxFailures times within
// window; after that it receives 429 with Retry-After until the oldest
// failure ages out. A successful (2xx) response clears the IP's record so a
// user who finally types the right password is not punished afterwards.
type AuthThrottle struct {
	maxFailures int
	window      time.Duration
	now         func() time.Time

	mu       sync.Mutex
	failures map[string][]time.Time
	sweptAt  time.Time
}

// NewAuthThrottle returns a throttle allowing maxFailures failed attempts per
// window per client IP.
func NewAuthThrottle(maxFailures int, window time.Duration) *AuthThrottle {
	if maxFailures <= 0 {
		maxFailures = 10
	}
	if window <= 0 {
		window = 10 * time.Minute
	}
	return &AuthThrottle{
		maxFailures: maxFailures,
		window:      window,
		now:         time.Now,
		failures:    make(map[string][]time.Time),
	}
}

// Handler returns the gin middleware.
func (t *AuthThrottle) Handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.ClientIP()
		if wait := t.blockedFor(key); wait > 0 {
			secs := int(math.Ceil(wait.Seconds()))
			c.Header("Retry-After", strconv.Itoa(secs))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error":               "too many failed attempts, please try again later",
				"retry_after_seconds": secs,
			})
			return
		}
		c.Next()
		status := c.Writer.Status()
		switch {
		case status >= 200 && status < 300:
			t.reset(key)
		case status >= 400 && status < 500 && status != http.StatusTooManyRequests:
			t.record(key)
		}
	}
}

func (t *AuthThrottle) prune(list []time.Time, now time.Time) []time.Time {
	cut := 0
	for cut < len(list) && now.Sub(list[cut]) >= t.window {
		cut++
	}
	return list[cut:]
}

func (t *AuthThrottle) blockedFor(key string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	list := t.prune(t.failures[key], now)
	if len(list) == 0 {
		delete(t.failures, key)
		return 0
	}
	t.failures[key] = list
	if len(list) < t.maxFailures {
		return 0
	}
	return t.window - now.Sub(list[len(list)-t.maxFailures])
}

func (t *AuthThrottle) record(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	list := append(t.prune(t.failures[key], now), now)
	if len(list) > t.maxFailures {
		list = list[len(list)-t.maxFailures:]
	}
	t.failures[key] = list
	t.sweep(now)
}

func (t *AuthThrottle) reset(key string) {
	t.mu.Lock()
	delete(t.failures, key)
	t.mu.Unlock()
}

// sweep drops stale keys at most once per window so the map cannot grow
// without bound under a spray of source addresses. Called with mu held.
func (t *AuthThrottle) sweep(now time.Time) {
	if now.Sub(t.sweptAt) < t.window {
		return
	}
	t.sweptAt = now
	for k, list := range t.failures {
		if list = t.prune(list, now); len(list) == 0 {
			delete(t.failures, k)
		} else {
			t.failures[k] = list
		}
	}
}
