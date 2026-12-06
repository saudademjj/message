package server

import (
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	defaultRateLimitEntryTTL   = 30 * time.Minute
	defaultRateLimitMaxEntries = 10000
)

type limiterEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

type keyedRateLimiter struct {
	mu              sync.Mutex
	entries         map[string]*limiterEntry
	limit           rate.Limit
	burst           int
	entryTTL        time.Duration
	maxEntries      int
	cleanupInterval time.Duration
	lastCleanup     time.Time
	now             func() time.Time
}

func newKeyedRateLimiter(limit rate.Limit, burst int, entryTTL time.Duration) *keyedRateLimiter {
	if burst < 1 {
		burst = 1
	}
	if entryTTL <= 0 {
		entryTTL = defaultRateLimitEntryTTL
	}
	cleanupInterval := time.Minute
	if entryTTL < cleanupInterval {
		cleanupInterval = entryTTL
	}
	if cleanupInterval <= 0 {
		cleanupInterval = time.Second
	}
	return &keyedRateLimiter{
		entries:         make(map[string]*limiterEntry),
		limit:           limit,
		burst:           burst,
		entryTTL:        entryTTL,
		maxEntries:      defaultRateLimitMaxEntries,
		cleanupInterval: cleanupInterval,
		now:             time.Now,
	}
}

func perMinuteLimit(tokens int) rate.Limit {
	if tokens <= 0 {
		return 0
	}
	return rate.Limit(float64(tokens) / 60.0)
}

func (l *keyedRateLimiter) Allow(key string) bool {
	if l == nil {
		return true
	}
	now := l.now()
	return l.allowAt(key, now)
}

func (l *keyedRateLimiter) allowAt(key string, now time.Time) bool {
	normalized := strings.TrimSpace(key)
	if normalized == "" {
		normalized = "unknown"
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.lastCleanup.IsZero() || now.Sub(l.lastCleanup) >= l.cleanupInterval {
		l.cleanupLocked(now)
		l.lastCleanup = now
	}

	entry, found := l.entries[normalized]
	if !found {
		if l.maxEntries > 0 && len(l.entries) >= l.maxEntries {
			l.cleanupLocked(now)
			l.lastCleanup = now
			if len(l.entries) >= l.maxEntries {
				l.evictOldestLocked(len(l.entries) - l.maxEntries + 1)
			}
		}
		entry = &limiterEntry{limiter: rate.NewLimiter(l.limit, l.burst)}
		l.entries[normalized] = entry
	}
	entry.lastSeen = now

	return entry.limiter.AllowN(now, 1)
}

func (l *keyedRateLimiter) cleanupLocked(now time.Time) {
	if l.entryTTL <= 0 {
		return
	}
	for key, entry := range l.entries {
		if now.Sub(entry.lastSeen) > l.entryTTL {
			delete(l.entries, key)
		}
	}
}

func (l *keyedRateLimiter) evictOldestLocked(count int) {
	if count <= 0 || len(l.entries) == 0 {
		return
	}
	type keyAge struct {
		key      string
		lastSeen time.Time
	}
	items := make([]keyAge, 0, len(l.entries))
	for key, entry := range l.entries {
		items = append(items, keyAge{key: key, lastSeen: entry.lastSeen})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].lastSeen.Before(items[j].lastSeen)
	})
	if count > len(items) {
		count = len(items)
	}
	for i := 0; i < count; i++ {
		delete(l.entries, items[i].key)
	}
}

func clientKeyFromRequest(r *http.Request, trustProxyHeaders bool) string {
	if trustProxyHeaders {
		// Prefer standard reverse-proxy headers set by Nginx/Caddy over
		// CDN-specific headers (such as CF-Connecting-IP) which an attacker can
		// spoof whenever the server is not behind Cloudflare.
		if ip := extractForwardedFor(r.Header.Get("X-Forwarded-For")); ip != "" {
			return ip
		}
		if ip := normalizeClientIPCandidate(r.Header.Get("X-Real-IP")); ip != "" {
			return ip
		}
	}
	if ip := normalizeClientIPCandidate(r.RemoteAddr); ip != "" {
		return ip
	}
	return "unknown"
}

func extractForwardedFor(raw string) string {
	parts := strings.Split(raw, ",")
	for index := len(parts) - 1; index >= 0; index -= 1 {
		candidate := parts[index]
		if ip := normalizeClientIPCandidate(candidate); ip != "" {
			return ip
		}
	}
	return ""
}

func normalizeClientIPCandidate(raw string) string {
	candidate := strings.TrimSpace(raw)
	if candidate == "" {
		return ""
	}

	if host, _, err := net.SplitHostPort(candidate); err == nil {
		candidate = strings.TrimSpace(host)
	}

	candidate = strings.TrimPrefix(candidate, "[")
	candidate = strings.TrimSuffix(candidate, "]")

	if ip := net.ParseIP(candidate); ip != nil {
		return ip.String()
	}

	return ""
}

func respondRateLimited(w http.ResponseWriter, message string) {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		trimmed = "too many requests"
	}
	w.Header().Set("Retry-After", "60")
	respondJSON(w, http.StatusTooManyRequests, map[string]any{"error": trimmed})
}
