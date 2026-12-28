// Package middleware provides HTTP interceptors and security controls.
package middleware

import (
	"net/http"
	"net/url"
	"regexp"
	"shopMe/internal/reuse"
	"strconv"
	"strings"
	"time"

	"github.com/amarnathdbg101-coder/gox/cachex"
	"github.com/amarnathdbg101-coder/gox/mwx"
)

type jailRecord struct {
	reason    string
	expiresAt time.Time
}

var (
	ipJailCache = cachex.New[string, jailRecord](
		cachex.WithMaxEntries[string, jailRecord](20000),
		cachex.WithDefaultTTL[string, jailRecord](15*time.Minute),
	)

	// Pre-compiled WAF regular expressions for 0ms CPU overhead
	sqliRegex      = regexp.MustCompile(`(?i)(union\s+(all\s+)?select|select\s+[\w\*\s,]+\s+from|insert\s+into|delete\s+from|drop\s+(table|database)|alter\s+table|;\s*--|--\s*$|/\*.*\*/|or\s+['"\d\w]+=['"\d\w]+|benchmark\s*\(|sleep\s*\()`)
	traversalRegex = regexp.MustCompile(`(?i)(\.\.[/\\]\.\.[/\\]|/etc/passwd|/proc/self|windows[/\\]system32)`)
	xssRegex       = regexp.MustCompile(`(?i)(<script|javascript:|onerror\s*=|onload\s*=|document\.cookie|<iframe|<svg)`)
)

// PurgeExpiredJail is kept for compatibility; gox/cachex automatically evicts expired entries.
func PurgeExpiredJail() {}

// JailIP places an offending IP address in temporary quarantine using gox/cachex.
func JailIP(ip string, duration time.Duration, reason string) {
	if ip == "" || ip == "127.0.0.1" || ip == "::1" {
		return
	}

	ipJailCache.Set(ip, jailRecord{
		reason:    reason,
		expiresAt: time.Now().Add(duration),
	}, duration)
}

// IsIPJailed checks whether an IP is quarantined and returns remaining duration.
func IsIPJailed(ip string) (bool, string, int64) {
	rec, exists := ipJailCache.Get(ip)
	if !exists {
		return false, "", 0
	}

	remainingSeconds := int64(time.Until(rec.expiresAt).Seconds())
	if remainingSeconds < 0 {
		remainingSeconds = 0
	}

	return true, rec.reason, remainingSeconds
}

// ClearIPJail manually unjails an IP (useful for testing or administrative unbans).
func ClearIPJail(ip string) {
	ipJailCache.Delete(ip)
}

// Known malicious scanner User-Agent signatures
var knownMaliciousScanners = []string{
	"sqlmap",
	"nikto",
	"masscan",
	"nmap",
	"zgrab",
	"gobuster",
	"dirbuster",
	"wpscan",
	"openvas",
	"nessus",
	"acunetix",
	"havij",
	"netsparker",
	"morfeus",
	"paros",
	"arachni",
}

// Automated scraping tool user agents (blocked on mutating & sensitive routes)
var automatedScraperUAs = []string{
	"python-requests",
	"python-urllib",
	"aiohttp",
	"scrapy",
	"libwww-perl",
	"go-http-client",
	"httpx",
}

// Exploit probe path patterns that trigger instant IP jail
var exploitProbePaths = []string{
	"/.env",
	"/.git",
	"/wp-admin",
	"/wp-login.php",
	"/wp-content",
	"/wp-includes",
	"/xmlrpc.php",
	"/phpmyadmin",
	"/pma",
	"/.aws",
	"/actuator",
	"/solr",
	"/cgi-bin",
	"/shell.php",
	"/eval-stdin.php",
	"/boaform",
	"/vendor/phpunit",
	"/dump.sql",
	"/backup.sql",
	"/config.json",
	"/.ds_store",
}

// isExploitProbe checks if incoming URL path matches common vulnerability probes
func isExploitProbe(path string) bool {
	lower := strings.ToLower(path)
	for _, probe := range exploitProbePaths {
		if strings.HasPrefix(lower, probe) || strings.Contains(lower, probe) {
			return true
		}
	}
	return false
}

// isMaliciousScannerUA checks if User-Agent matches aggressive security testing tools
func isMaliciousScannerUA(ua string) bool {
	if ua == "" {
		return false
	}
	lower := strings.ToLower(ua)
	for _, scanner := range knownMaliciousScanners {
		if strings.Contains(lower, scanner) {
			return true
		}
	}
	return false
}

// isAutomatedScraperUA checks if User-Agent matches automated scripting frameworks
func isAutomatedScraperUA(ua string) bool {
	if ua == "" {
		return false
	}
	lower := strings.ToLower(ua)
	for _, scraper := range automatedScraperUAs {
		if strings.Contains(lower, scraper) {
			return true
		}
	}
	return false
}

// isMaliciousPayload inspects URL path and query parameters using in-memory WAF regex patterns
func isMaliciousPayload(urlPath, rawQuery string) (bool, string) {
	decodedQuery, err := url.QueryUnescape(rawQuery)
	if err != nil {
		decodedQuery = rawQuery
	}
	decodedPath, err := url.PathUnescape(urlPath)
	if err != nil {
		decodedPath = urlPath
	}

	target := decodedPath + " " + decodedQuery

	if sqliRegex.MatchString(target) {
		return true, "SQL Injection attempt"
	}
	if traversalRegex.MatchString(target) {
		return true, "Path Traversal attempt"
	}
	if xssRegex.MatchString(target) {
		return true, "Cross-Site Scripting (XSS) attempt"
	}

	return false, ""
}

// ValidateHoneypot inspects hidden bot trap fields.
// If populated, automatically quarantines the client IP and returns false.
func ValidateHoneypot(honeypotVal string, ip string) bool {
	if strings.TrimSpace(honeypotVal) != "" {
		JailIP(ip, 30*time.Minute, "honeypot trap triggered")
		return false
	}
	return true
}

// BodySizeGuard enforces maximum incoming request body size to block memory starvation attacks
func BodySizeGuard(defaultLimit int64) func(http.Handler) http.Handler {
	defaultLimiter := mwx.MaxBodyBytes(defaultLimit)
	multipartLimiter := mwx.MaxBodyBytes(120 << 20) // 120MB limit for multipart uploads (up to 10 raw HD camera images)

	return func(next http.Handler) http.Handler {
		defaultNext := defaultLimiter(next)
		multipartNext := multipartLimiter(next)

		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			contentType := strings.ToLower(r.Header.Get("Content-Type"))
			isMultipart := strings.HasPrefix(contentType, "multipart/form-data")
			maxBytes := defaultLimit
			if isMultipart {
				maxBytes = 120 << 20
			}

			if r.ContentLength > maxBytes && maxBytes > 0 {
				reuse.Error(w, http.StatusRequestEntityTooLarge, "Request payload exceeds maximum allowed size.")
				return
			}
			if isMultipart {
				multipartNext.ServeHTTP(w, r)
				return
			}
			defaultNext.ServeHTTP(w, r)
		})
	}
}

// BotGuard inspects requests for automated malicious bots, exploit scanners, and quarantined IPs.
// Legitimate browsers, mobile apps, and search engines pass with 0ms latency.
func BotGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := ExtractIP(r)

		// 1. Instant quarantine check (exempting health check and live autocomplete suggestions)
		isExemptPath := r.URL.Path == "/health" || strings.Contains(r.URL.Path, "/products/search/suggestions")
		if !isExemptPath {
			if jailed, reason, retryAfter := IsIPJailed(ip); jailed {
				w.Header().Set("Retry-After", strconv.FormatInt(retryAfter, 10))
				reuse.Error(w, http.StatusForbidden, "Access temporarily suspended due to security violations: "+reason)
				return
			}
		}

		// 2. Reject dangerous / non-standard HTTP methods (e.g. TRACE, CONNECT, TRACK)
		if r.Method == "TRACE" || r.Method == "CONNECT" || r.Method == "TRACK" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			reuse.Error(w, http.StatusMethodNotAllowed, "HTTP method not permitted.")
			return
		}

		// 3. Reject missing Host header
		if strings.TrimSpace(r.Host) == "" {
			reuse.Error(w, http.StatusBadRequest, "Invalid request: Host header is required.")
			return
		}

		// 4. In-Memory WAF Inspection: Detect SQLi, Path Traversal, and XSS in URL & Queries
		if malicious, rule := isMaliciousPayload(r.URL.Path, r.URL.RawQuery); malicious {
			JailIP(ip, 30*time.Minute, "WAF triggered: "+rule)
			reuse.Error(w, http.StatusForbidden, "Access denied: Malicious request pattern detected by WAF.")
			return
		}

		// 5. Exploit path probing detection (Instant 30-minute quarantine)
		if isExploitProbe(r.URL.Path) {
			JailIP(ip, 30*time.Minute, "exploit probe: "+r.URL.Path)
			reuse.Error(w, http.StatusForbidden, "Access denied: Malicious vulnerability probe detected.")
			return
		}

		ua := r.UserAgent()

		// 6. Known malicious security scanner detection
		if isMaliciousScannerUA(ua) {
			JailIP(ip, 15*time.Minute, "malicious scanner signature: "+ua)
			reuse.Error(w, http.StatusForbidden, "Access denied: Automated security scanner blocked.")
			return
		}

		// 7. Block automated scrapers and bots on sensitive mutating operations
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			// Require User-Agent on mutating operations
			if strings.TrimSpace(ua) == "" {
				reuse.Error(w, http.StatusBadRequest, "Invalid request: User-Agent header is required.")
				return
			}

			// Block automated scripts (curl, python-requests, etc.) on auth / write endpoints
			if isAutomatedScraperUA(ua) {
				reuse.Error(w, http.StatusForbidden, "Automated script client not permitted on this endpoint.")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}
