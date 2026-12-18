package middleware

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

const loginAttemptLimit = 30
const loginAttemptWindow = time.Minute

// Count all attempts (including malformed requests and successful logins) before
// parsing credentials or accessing MySQL/bcrypt. One atomic Redis script shares
// the budget across instances and never extends a blocked peer's cooldown.
var loginAttemptScript = redis.NewScript(`
local count = tonumber(redis.call('GET', KEYS[1]) or '0')
if count >= tonumber(ARGV[1]) then
    return {0, redis.call('PTTL', KEYS[1])}
end
count = redis.call('INCR', KEYS[1])
if count == 1 then
    redis.call('PEXPIRE', KEYS[1], ARGV[2])
end
return {1, redis.call('PTTL', KEYS[1])}
`)

// Only an explicitly listed direct HTTP ingress may replace the login peer.
// It must overwrite X-Forwarded-For with a single address. Other routes
// continue to use the socket peer, including public and device credentials.
func LoginRateLimit(rdb *redis.Client, proxies ...netip.Addr) gin.HandlerFunc {
	return peerLimit(rdb, "auth:login-rate", loginAttemptLimit, "login", proxies...)
}

func loginSource(req *http.Request, proxies []netip.Addr) (string, bool) {
	peer, err := netip.ParseAddrPort(req.RemoteAddr)
	if err != nil || !slices.Contains(proxies, peer.Addr().Unmap()) {
		return req.RemoteAddr, true
	}
	values := req.Header.Values("X-Forwarded-For")
	if len(values) != 1 {
		return "", false
	}
	client, err := netip.ParseAddr(values[0])
	if err != nil || client.Zone() != "" {
		return "", false
	}
	client = client.Unmap()
	if !client.IsGlobalUnicast() && !client.IsLoopback() {
		return "", false
	}
	// Port is discarded by peerKey; never rewrite the request or Gin's trust settings.
	return netip.AddrPortFrom(client, 0).String(), true
}

func PublicShareRateLimit(rdb *redis.Client, download bool) gin.HandlerFunc {
	if download {
		return peerLimit(rdb, "share:download-rate", 20, "share download")
	}
	return peerLimit(rdb, "share:info-rate", 60, "share access")
}

func AgentEnrollmentRateLimit(rdb *redis.Client) gin.HandlerFunc {
	return peerLimit(rdb, "agent:enroll-rate", 30, "registration")
}

func AgentCredentialRateLimit(rdb *redis.Client) gin.HandlerFunc {
	return peerLimit(rdb, "agent:credential-rate", 240, "device authentication")
}

func peerLimit(rdb *redis.Client, namespace string, limit int, operation string, proxies ...netip.Addr) gin.HandlerFunc {
	return func(c *gin.Context) {
		remote := c.Request.RemoteAddr
		if len(proxies) > 0 {
			source, ok := loginSource(c.Request, proxies)
			if !ok {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid login proxy source"})
				return
			}
			remote = source
		}
		key, ok := peerKey(remote, namespace)
		if !ok || rdb == nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": operation + " protection unavailable"})
			return
		}
		result, err := loginAttemptScript.Run(c.Request.Context(), rdb, []string{key}, limit, loginAttemptWindow.Milliseconds()).Int64Slice()
		if err != nil || len(result) != 2 || result[1] < 0 {
			// Redis errors must not silently remove brute-force protection.
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": operation + " protection unavailable"})
			return
		}
		if result[0] == 0 {
			retrySeconds := max(int64(1), (result[1]+999)/1000)
			c.Header("Retry-After", strconv.FormatInt(retrySeconds, 10))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many " + operation + " attempts; retry later"})
			return
		}
		c.Next()
	}
}

func loginPeerKey(remoteAddr string) (string, bool) { return peerKey(remoteAddr, "auth:login-rate") }

func peerKey(remoteAddr, namespace string) (string, bool) {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return "", false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return "", false
	}
	// IPv4-mapped IPv6 and IPv6 textual variants must share the same budget.
	peer := ip.Unmap().WithZone("").String()
	return fmt.Sprintf("%s:%x", namespace, sha256.Sum256([]byte(peer))), true
}
