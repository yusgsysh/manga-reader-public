package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"manga-reader/internal/config"
	"manga-reader/internal/exhentai"
	"manga-reader/internal/httpx"
	"manga-reader/internal/usercookie"
)

// cookieBody accepts either a browser-style cookie header in "cookie" or the
// four individual fields. Secrets are write-only: no response ever echoes them.
type cookieBody struct {
	Cookie      string `json:"cookie"`
	IpbMemberID string `json:"ipb_member_id"`
	IpbPassHash string `json:"ipb_pass_hash"`
	Igneous     string `json:"igneous"`
	SK          string `json:"sk"`
	Site        string `json:"site"`
}

func (b cookieBody) config() config.CookieConfig {
	cfg := config.ParseCookieString(b.Cookie)
	if strings.TrimSpace(b.IpbMemberID) != "" {
		cfg.IpbMemberID = strings.TrimSpace(b.IpbMemberID)
	}
	if strings.TrimSpace(b.IpbPassHash) != "" {
		cfg.IpbPassHash = strings.TrimSpace(b.IpbPassHash)
	}
	if strings.TrimSpace(b.Igneous) != "" {
		cfg.Igneous = strings.TrimSpace(b.Igneous)
	}
	if strings.TrimSpace(b.SK) != "" {
		cfg.SK = strings.TrimSpace(b.SK)
	}
	// Re-parse the encoded form so structured fields get the same trimming
	// and quote/separator cleanup as a pasted cookie header.
	return config.ParseCookieString(cfg.Encode())
}

// hasCookieInput reports whether any credential field was supplied, so a body
// with only a site change can take the site-only path.
func (b cookieBody) hasCookieInput() bool {
	return strings.TrimSpace(b.Cookie) != "" ||
		strings.TrimSpace(b.IpbMemberID) != "" ||
		strings.TrimSpace(b.IpbPassHash) != "" ||
		strings.TrimSpace(b.Igneous) != "" ||
		strings.TrimSpace(b.SK) != ""
}

func (s *Server) requireCookieService(c *gin.Context) *usercookie.Service {
	if s.UserCookies == nil {
		httpx.JSON(c, http.StatusServiceUnavailable, gin.H{"error": "user settings are not configured"})
		return nil
	}
	return s.UserCookies
}

func (s *Server) handleCookieGet(c *gin.Context) {
	uid, ok := s.requireUser(c)
	if !ok {
		return
	}
	svc := s.requireCookieService(c)
	if svc == nil {
		return
	}
	summary, err := svc.Summary(c.Request.Context(), uid)
	if err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "read cookie settings failed"})
		return
	}
	httpx.JSON(c, http.StatusOK, summary)
}

func (s *Server) handleCookiePut(c *gin.Context) {
	uid, ok := s.requireUser(c)
	if !ok {
		return
	}
	svc := s.requireCookieService(c)
	if svc == nil {
		return
	}
	httpx.LimitRequestBody(c, 32<<10)
	var body cookieBody
	if err := httpx.BindJSON(c, &body); err != nil {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	cfg := body.config()
	if !cfg.IsValid() {
		// A partial update is allowed once a cookie exists: merge whatever
		// fields were supplied into the stored credentials (e.g. a freshly
		// rotated igneous) instead of forcing a full re-paste.
		if body.hasCookieInput() {
			current, err := svc.Config(c.Request.Context(), uid)
			if err != nil {
				httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "read cookie settings failed"})
				return
			}
			cfg = current.MergedWith(cfg)
			if cfg.IsValid() && strings.TrimSpace(body.Site) == "" {
				// Credentials-only update: keep the existing site preference.
				if site, err := svc.Site(c.Request.Context(), uid); err == nil {
					body.Site = site
				}
			}
		}
		if !cfg.IsValid() {
			// A site-only update never needs credentials. Without a stored
			// cookie an account may still pick e-hentai, where public browsing
			// is anonymous; exhentai needs a session.
			if !body.hasCookieInput() && strings.TrimSpace(body.Site) != "" {
				site, err := usercookie.NormalizeSite(body.Site)
				if err != nil {
					httpx.JSON(c, http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				current, err := svc.Summary(c.Request.Context(), uid)
				if err != nil {
					httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "read cookie settings failed"})
					return
				}
				if current.Configured || site == usercookie.SiteEHentai {
					if _, err := svc.SaveSite(c.Request.Context(), uid, site); err != nil {
						httpx.JSON(c, http.StatusBadRequest, gin.H{"error": err.Error()})
						return
					}
					updated, err := svc.Summary(c.Request.Context(), uid)
					if err != nil {
						httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "read cookie settings failed"})
						return
					}
					httpx.JSON(c, http.StatusOK, updated)
					return
				}
			}
			httpx.JSON(c, http.StatusBadRequest, gin.H{"error": "ipb_member_id and ipb_pass_hash are required"})
			return
		}
	}
	summary, err := svc.SaveCookie(c.Request.Context(), uid, cfg, body.Site)
	if err != nil {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	httpx.JSON(c, http.StatusOK, summary)
}

func (s *Server) handleCookieDelete(c *gin.Context) {
	uid, ok := s.requireUser(c)
	if !ok {
		return
	}
	svc := s.requireCookieService(c)
	if svc == nil {
		return
	}
	if err := svc.ClearCookie(c.Request.Context(), uid); err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "clear cookie failed"})
		return
	}
	summary, err := svc.Summary(c.Request.Context(), uid)
	if err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "read cookie settings failed"})
		return
	}
	httpx.JSON(c, http.StatusOK, summary)
}

func (s *Server) handleCookieVerify(c *gin.Context) {
	uid, ok := s.requireUser(c)
	if !ok {
		return
	}
	svc := s.requireCookieService(c)
	if svc == nil {
		return
	}
	client, err := svc.Client(c.Request.Context(), uid)
	if err != nil {
		if errors.Is(err, usercookie.ErrNotConfigured) {
			httpx.JSON(c, http.StatusPreconditionFailed, gin.H{"error": "exhentai cookie is not configured"})
			return
		}
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "load exhentai session failed"})
		return
	}
	status, conclusive := classifyCookieVerify(exhentai.VerifySession(c.Request.Context(), client))
	if !conclusive {
		// A timeout, network failure, rate limit or upstream 5xx says nothing
		// about the cookie itself: keep the stored status instead of marking
		// valid credentials invalid.
		httpx.JSON(c, http.StatusBadGateway, gin.H{"error": "cookie verification failed: upstream unavailable"})
		return
	}
	if err := svc.SetStatus(c.Request.Context(), uid, status); err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "record cookie status failed"})
		return
	}
	summary, err := svc.Summary(c.Request.Context(), uid)
	if err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "read cookie settings failed"})
		return
	}
	httpx.JSON(c, http.StatusOK, summary)
}

// classifyCookieVerify decides whether a VerifySession error is a conclusion
// about the account's credentials. Only authentication rejections and
// non-transient 4xx answers mark the cookie invalid; network errors, timeouts,
// 429 and 5xx stay inconclusive so verification does not destroy a working
// session's status during an upstream outage.
func classifyCookieVerify(err error) (status string, conclusive bool) {
	if err == nil {
		return usercookie.StatusValid, true
	}
	if errors.Is(err, exhentai.ErrSadPanda) || errors.Is(err, exhentai.ErrIPBanned) {
		return usercookie.StatusInvalid, true
	}
	code := exhentai.HTTPStatusCode(err)
	if code >= 400 && code < 500 && code != http.StatusRequestTimeout && code != http.StatusTooManyRequests {
		return usercookie.StatusInvalid, true
	}
	return "", false
}
