// Package auth implements the multi-user login flow: Argon2id password
// storage, HS256 access tokens, rotating opaque refresh tokens, the Gin
// middleware that guards every user-private API route, and /api/auth/*.
package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"manga-reader/internal/ident"

	"manga-reader/internal/config"
	"manga-reader/internal/ent"
	"manga-reader/internal/ent/refreshtoken"
	"manga-reader/internal/ent/user"
	"manga-reader/internal/httpx"
	"manga-reader/internal/requestid"
)

const (
	// CookieName carries the short-lived access JWT. It restores the session
	// after a refresh and authenticates direct download links (Prefill ZIP),
	// images and EventSource without JavaScript. RefreshCookieName is the
	// separate rotating credential used only by /api/auth/*.
	CookieName = "manga_reader_auth"

	// principalKey is private so handlers cannot be tricked into trusting a
	// client-supplied value through c.Set.
	principalKey = "auth.principal"

	// Login rate limit (per client IP) protects the Argon2id verifier from
	// being used as a memory/CPU amplification oracle: 30 attempts may burst,
	// then tokens refill at one per second.
	loginRate  = 1.0
	loginBurst = 30.0
)

// Principal is the authenticated identity attached by Middleware. User IDs
// from request bodies or queries are never used in its place.
type Principal struct {
	ID           ident.UUID
	Username     string
	Role         string
	TokenVersion int
}

// Service owns JWT verification and the login/logout/me endpoints.
type Service struct {
	db     *ent.Client
	cfg    config.AuthConfig
	tokens *tokenManager

	loginMu      sync.Mutex
	loginClients map[string]*loginBucket

	// setupMu serializes first-boot admin registration so two concurrent
	// requests cannot both observe an empty users table and create admins.
	setupMu sync.Mutex

	// passkeyMu guards the short-lived WebAuthn ceremonies kept between the
	// begin and finish requests. Server-side state (not a client cookie) holds
	// the challenge, so a browser cannot tamper with or replay it.
	passkeyMu         sync.Mutex
	passkeyCeremonies map[string]*passkeyCeremony

	// mfaTokens signs the short-lived step-up token issued after a correct
	// password when TOTP is enabled. It uses a distinct issuer, so it can
	// never be mistaken for an access token.
	mfaTokens *tokenManager
	// totpKey seals TOTP secrets at rest (AES-256-GCM).
	totpKey     []byte
	totpClients map[string]*loginBucket
}

type loginBucket struct {
	tokens float64
	last   time.Time
}

// New builds the auth service. Authentication is always on: the SPA login page
// and the default-deny middleware are the only entry points to user data.
func New(db *ent.Client, cfg config.AuthConfig) *Service {
	if cfg.JWTExpiresIn <= 0 {
		cfg.JWTExpiresIn = 15 * time.Minute
	}
	if cfg.JWTRefreshExpiresIn <= 0 {
		cfg.JWTRefreshExpiresIn = 30 * 24 * time.Hour
	}
	if cfg.WebAuthn.RPDisplayName == "" {
		cfg.WebAuthn.RPDisplayName = "Manga Reader"
	}
	if cfg.TOTPIssuer == "" {
		cfg.TOTPIssuer = "Manga Reader"
	}
	return &Service{
		db:                db,
		cfg:               cfg,
		tokens:            newTokenManager(cfg.JWTSecret, cfg.JWTIssuer, cfg.JWTExpiresIn),
		mfaTokens:         newTokenManager(cfg.JWTSecret, cfg.JWTIssuer+"/mfa", mfaTokenTTL),
		totpKey:           deriveTOTPKey(cfg.JWTSecret),
		loginClients:      make(map[string]*loginBucket),
		totpClients:       make(map[string]*loginBucket),
		passkeyCeremonies: make(map[string]*passkeyCeremony),
	}
}

// EnsureAdmin seeds the first administrator when the users table is empty.
// Existing rows are never modified, so changing ADMIN_PASSWORD in the
// environment cannot silently reset an operator's password. When no admin
// credentials are configured the instance is left uninitialized instead: the
// operator then creates the first administrator through the web setup page
// (POST /api/auth/register).
func (s *Service) EnsureAdmin(ctx context.Context) (bool, error) {
	if s.db == nil {
		return false, errors.New("auth database is nil")
	}

	count, err := s.db.User.Query().Count(ctx)
	if err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	if count > 0 {
		return false, nil
	}

	// No env-configured password: skip seeding so the web setup page can run.
	if s.cfg.AdminPassword == "" {
		return false, nil
	}
	if s.cfg.AdminUsername == "" {
		return false, errors.New("ADMIN_PASSWORD is set but ADMIN_USERNAME is empty")
	}
	if len(s.cfg.AdminPassword) < 8 {
		return false, errors.New("ADMIN_PASSWORD must be at least 8 characters")
	}

	hash, err := HashPassword(s.cfg.AdminPassword)
	if err != nil {
		return false, err
	}
	_, err = s.db.User.Create().
		SetUsername(s.cfg.AdminUsername).
		SetPasswordHash(hash).
		SetRole(config.RoleAdmin).
		SetStatus(config.StatusActive).
		Save(ctx)
	if err != nil {
		return false, fmt.Errorf("create administrator: %w", err)
	}
	return true, nil
}

// IsInitialized reports whether at least one account exists, i.e. whether the
// first administrator has already been created (via env vars or the web setup
// page).
func (s *Service) IsInitialized(ctx context.Context) (bool, error) {
	if s.db == nil {
		return false, errors.New("auth database is nil")
	}
	count, err := s.db.User.Query().Count(ctx)
	if err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	return count > 0, nil
}

// publicAPIs are the only routes reachable without a JWT. Every route that
// touches user data, including gallery/search/image proxies (which need the
// caller's ExHentai cookie and are reachable from <img>/EventSource through the
// HttpOnly session cookie), requires an authenticated user. Sync peer endpoints
// keep their own sync-key middleware and never accept a user JWT.
var publicAPIs = map[string]struct{}{
	"/api/auth/login":    {},
	"/api/auth/register": {},
	"/api/auth/status":   {},
	"/api/auth/refresh":  {},

	// Passkey login is passwordless: the browser must be able to start and
	// finish a discoverable ceremony while signed out. Registration and
	// passkey management stay behind the normal JWT middleware.
	"/api/auth/passkey/login/begin":  {},
	"/api/auth/passkey/login/finish": {},

	// TOTP verification is the second step of password login: the caller has
	// only the short-lived mfa_token, not a session yet.
	"/api/auth/totp/verify": {},

	// Peer sync is authenticated by sync-key middleware in the sync service.
	"/api/sync/push":   {},
	"/api/sync/events": {},
}

// IsPublicAPI reports whether the matched route template is public.
func IsPublicAPI(route string) bool {
	_, ok := publicAPIs[route]
	return ok
}

// Middleware verifies Authorization: Bearer <jwt> (or the HttpOnly cookie)
// for every non-public /api/* route and injects a Principal into context.
func (s *Service) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		route := c.FullPath()
		if route == "" {
			// Unknown paths fall through to Gin's 404; they are not an auth
			// bypass because no handler will run.
			c.Next()
			return
		}
		if !strings.HasPrefix(route, "/api/") || IsPublicAPI(route) {
			c.Next()
			return
		}

		principal, err := s.authenticate(c)
		if err != nil {
			// An expired or stale access credential only invalidates the access
			// cookie. The refresh cookie is a separate, longer-lived credential:
			// clearing it here would end a perfectly refreshable session on every
			// access-token expiry (and on cookie-authenticated asset requests).
			s.clearAccessCookie(c)
			httpx.AbortWithStatusJSON(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Set(principalKey, principal)
		c.Next()
	}
}

func (s *Service) authenticate(c *gin.Context) (Principal, error) {
	raw, err := tokenFromRequest(c)
	if err != nil {
		return Principal{}, err
	}
	claims, err := s.tokens.parse(raw)
	if err != nil {
		return Principal{}, err
	}
	id, err := ident.Parse(claims.Subject)
	if err != nil || id == ident.Nil() {
		return Principal{}, ErrInvalidToken
	}

	u, err := s.db.User.Get(c.Request.Context(), id)
	if err != nil {
		return Principal{}, ErrInvalidToken
	}
	// Logout increments token_version, which invalidates every token that was
	// issued before it (not just the copy in this browser).
	if u.Status != config.StatusActive || u.ID != claims.UserID || u.Role != claims.Role {
		return Principal{}, ErrInvalidToken
	}
	if u.TokenVersion != claims.TokenVersion {
		return Principal{}, ErrInvalidToken
	}
	return Principal{
		ID:           u.ID,
		Username:     u.Username,
		Role:         u.Role,
		TokenVersion: u.TokenVersion,
	}, nil
}

// tokenFromRequest prefers the explicit Authorization header (API clients,
// desktop sync) and falls back to the HttpOnly cookie (browser).
func tokenFromRequest(c *gin.Context) (string, error) {
	if header := strings.TrimSpace(c.GetHeader("Authorization")); header != "" {
		scheme, value, ok := strings.Cut(header, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(value) == "" {
			return "", ErrInvalidToken
		}
		return strings.TrimSpace(value), nil
	}
	if cookie, err := c.Cookie(CookieName); err == nil && cookie != "" {
		return cookie, nil
	}
	return "", ErrInvalidToken
}

// PrincipalFrom returns the identity attached by Middleware, if any.
func PrincipalFrom(c *gin.Context) (Principal, bool) {
	value, ok := c.Get(principalKey)
	if !ok {
		return Principal{}, false
	}
	principal, ok := value.(Principal)
	return principal, ok
}

// RegisterRoutes mounts the public auth endpoints plus the protected logout
// route. The middleware is applied globally by main, so logout is protected by
// the same default-deny rule as the rest of the API.
func (s *Service) RegisterRoutes(r gin.IRouter) {
	r.POST("/api/auth/login", noStore, s.handleLogin)
	r.POST("/api/auth/register", noStore, s.handleRegister)
	r.GET("/api/auth/status", noStore, s.handleStatus)
	r.POST("/api/auth/logout", noStore, s.handleLogout)
	r.POST("/api/auth/refresh", noStore, s.handleRefresh)

	// Passkeys. The two login routes are public; the rest require the normal
	// session and only ever touch the authenticated principal's credentials.
	r.POST("/api/auth/passkey/login/begin", noStore, s.handlePasskeyLoginBegin)
	r.POST("/api/auth/passkey/login/finish", noStore, s.handlePasskeyLoginFinish)
	r.GET("/api/auth/passkeys", noStore, s.handlePasskeyList)
	r.POST("/api/auth/passkeys/register/begin", noStore, s.handlePasskeyRegisterBegin)
	r.POST("/api/auth/passkeys/register/finish", noStore, s.handlePasskeyRegisterFinish)
	r.PATCH("/api/auth/passkeys/:id", noStore, s.handlePasskeyRename)
	r.DELETE("/api/auth/passkeys/:id", noStore, s.handlePasskeyDelete)

	// TOTP two-factor authentication. /verify is public (step two of login);
	// the rest manage the signed-in user's own configuration.
	r.POST("/api/auth/totp/verify", noStore, s.handleTOTPVerify)
	r.GET("/api/auth/totp", noStore, s.handleTOTPStatus)
	r.POST("/api/auth/totp/setup", noStore, s.handleTOTPSetup)
	r.POST("/api/auth/totp/enable", noStore, s.handleTOTPEnable)
	r.POST("/api/auth/totp/disable", noStore, s.handleTOTPDisable)
	r.POST("/api/auth/totp/recovery-codes", noStore, s.handleTOTPRegenerateRecoveryCodes)
}

func noStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Next()
}

// userJSON is the identity shape shared by the auth endpoints. /status (the
// session probe), login and register all return it, so the SPA never needs a
// second request to learn who is signed in.
func userJSON(id ident.UUID, username, role string) gin.H {
	return gin.H{
		"id":       id,
		"user_id":  id,
		"username": username,
		"role":     role,
	}
}

// sessionResponse is the login/register/passkey/refresh payload. Keeping it in
// one place means every login method issues the same token pair and identity.
func (s *Service) sessionResponse(tokens sessionTokens, u *ent.User) gin.H {
	return gin.H{
		"access_token":       tokens.accessToken,
		"refresh_token":      tokens.refreshToken,
		"token_type":         "Bearer",
		"expires_in":         s.cfg.ExpiresInSeconds(),
		"refresh_expires_in": s.cfg.RefreshExpiresInSeconds(),
		"user":               userJSON(u.ID, u.Username, u.Role),
	}
}

// handleStatus answers the SPA's boot probe. It stays public so a signed-out
// visitor can discover the first-run state, but when the request does carry a
// valid session (HttpOnly cookie or bearer token) the identity is included
// here too. The refresh path therefore restores auth in a single round-trip.
func (s *Service) handleStatus(c *gin.Context) {
	initialized, err := s.IsInitialized(c.Request.Context())
	if err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "failed to read auth status"})
		return
	}

	// A missing, stale or revoked token just means "signed out"; the protected
	// routes still reject it and clear only the access cookie. Never fail the
	// probe here: boot must be able to tell "signed out" apart from "server error".
	var user any
	if principal, err := s.authenticate(c); err == nil {
		user = userJSON(principal.ID, principal.Username, principal.Role)
	} else if cookie, err := c.Cookie(RefreshCookieName); err == nil && cookie != "" {
		// A page reload usually arrives after the in-memory access token is
		// gone. Restore through the refresh cookie in the same boot probe and
		// rotate the refresh credential while doing so.
		if tokens, err := s.rotateRefreshToken(c.Request.Context(), cookie); err == nil {
			s.setSessionCookies(c, tokens)
			user = userJSON(tokens.user.ID, tokens.user.Username, tokens.user.Role)
		} else if errors.Is(err, ErrInvalidRefreshToken) {
			// The refresh credential itself is dead; clear both cookies so a
			// stale access cookie cannot linger on the browser.
			s.clearCookie(c)
		}
	}

	httpx.JSON(c, http.StatusOK, gin.H{
		"initialized": initialized,
		"user":        user,
	})
}

// handleRegister creates the first administrator through the web setup page. It
// only runs while the users table is empty; once any account exists it returns
// 409 so the endpoint cannot be used to mint additional administrators.
func (s *Service) handleRegister(c *gin.Context) {
	if !s.allowLogin(c.ClientIP()) {
		c.Header("Retry-After", "60")
		httpx.JSON(c, http.StatusTooManyRequests, gin.H{"error": "too many requests"})
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := httpx.BindJSON(c, &body); err != nil {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if body.Username == "" || len(body.Password) < 8 {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": "username and a password of at least 8 characters are required"})
		return
	}

	// Hash before taking the lock: Argon2id is deliberately slow and must not
	// extend the critical section.
	hash, err := HashPassword(body.Password)
	if err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "password hashing failed"})
		return
	}

	ctx := c.Request.Context()
	s.setupMu.Lock()
	defer s.setupMu.Unlock()

	initialized, err := s.IsInitialized(ctx)
	if err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "failed to read auth status"})
		return
	}
	if initialized {
		httpx.JSON(c, http.StatusConflict, gin.H{"error": "already initialized"})
		return
	}

	u, err := s.db.User.Create().
		SetUsername(body.Username).
		SetPasswordHash(hash).
		SetRole(config.RoleAdmin).
		SetStatus(config.StatusActive).
		Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			httpx.JSON(c, http.StatusConflict, gin.H{"error": "username already exists"})
			return
		}
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "create administrator failed"})
		return
	}

	tokens, err := s.issueSession(ctx, u)
	if err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "registration failed"})
		return
	}
	s.setSessionCookies(c, tokens)
	slog.Info("administrator registered",
		"request_id", requestid.From(c),
		"username", u.Username,
	)
	httpx.JSON(c, http.StatusOK, s.sessionResponse(tokens, u))
}

func (s *Service) handleLogin(c *gin.Context) {
	if !s.allowLogin(c.ClientIP()) {
		c.Header("Retry-After", "60")
		httpx.JSON(c, http.StatusTooManyRequests, gin.H{"error": "too many login attempts"})
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := httpx.BindJSON(c, &body); err != nil {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	loginResult := "failure"
	defer func() {
		slog.Info("user login",
			"request_id", requestid.From(c),
			"username", body.Username,
			"result", loginResult,
		)
	}()
	if body.Username == "" || body.Password == "" {
		// Same message as a wrong password: do not reveal which field failed.
		httpx.JSON(c, http.StatusUnauthorized, gin.H{"error": "invalid username or password"})
		return
	}

	ctx := c.Request.Context()
	u, err := s.db.User.Query().
		Where(
			user.UsernameEQ(body.Username),
			user.StatusEQ(config.StatusActive),
		).
		Only(ctx)
	if err != nil {
		if !ent.IsNotFound(err) {
			httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "login failed"})
			return
		}
		// Hash the supplied password anyway so a missing username and a wrong
		// password cost roughly the same Argon2id work.
		_, _ = HashPassword(body.Password)
		httpx.JSON(c, http.StatusUnauthorized, gin.H{"error": "invalid username or password"})
		return
	}
	if !VerifyPassword(u.PasswordHash, body.Password) {
		httpx.JSON(c, http.StatusUnauthorized, gin.H{"error": "invalid username or password"})
		return
	}

	// Password alone is not a complete login while TOTP is enabled. Return a
	// short-lived step-up token and let the SPA ask for the code; no auth
	// cookie or access token is issued here.
	if u.TotpEnabled {
		mfaToken, _, err := s.mfaTokens.issue(u.ID, u.Username, u.Role, u.TokenVersion)
		if err != nil {
			httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "login failed"})
			return
		}
		loginResult = "mfa_required"
		httpx.JSON(c, http.StatusOK, gin.H{
			"mfa_required": true,
			"mfa_token":    mfaToken,
			"expires_in":   int(mfaTokenTTL / time.Second),
			"method":       "totp",
		})
		return
	}

	tokens, err := s.issueSession(ctx, u)
	if err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "login failed"})
		return
	}
	s.setSessionCookies(c, tokens)
	loginResult = "success"
	httpx.JSON(c, http.StatusOK, s.sessionResponse(tokens, u))
}

func (s *Service) handleLogout(c *gin.Context) {
	principal, ok := PrincipalFrom(c)
	if !ok {
		httpx.AbortWithStatusJSON(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	// Bump token_version so this and every other outstanding access token for
	// the account fail validation immediately, and delete every refresh token
	// so a copied browser cookie cannot mint a replacement session.
	ctx := c.Request.Context()
	tx, err := s.db.Tx(ctx)
	if err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "logout failed"})
		return
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.User.Update().
		Where(user.ID(principal.ID)).
		AddTokenVersion(1).
		Exec(ctx); err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "logout failed"})
		return
	}
	if _, err := tx.RefreshToken.Delete().
		Where(refreshtoken.UserIDEQ(principal.ID)).
		Exec(ctx); err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "logout failed"})
		return
	}
	if err := tx.Commit(); err != nil {
		httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "logout failed"})
		return
	}
	s.clearCookie(c)
	httpx.JSON(c, http.StatusOK, gin.H{"success": true})
}

func (s *Service) setSessionCookies(c *gin.Context, tokens sessionTokens) {
	s.setAccessCookie(c, tokens.accessToken, tokens.accessExpires)
	s.setRefreshCookie(c, tokens.refreshToken, tokens.refreshExpires)
}

func (s *Service) setAccessCookie(c *gin.Context, token string, expires time.Time) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure(c),
		// Lax keeps the cookie on top-level navigations/refresh while
		// blocking cross-site subrequests; csrfGuard independently rejects
		// cross-origin state-changing requests.
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
		MaxAge:   s.cfg.ExpiresInSeconds(),
	})
}

func (s *Service) setRefreshCookie(c *gin.Context, token string, expires time.Time) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    token,
		Path:     refreshCookiePath,
		HttpOnly: true,
		Secure:   s.cookieSecure(c),
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
		MaxAge:   s.cfg.RefreshExpiresInSeconds(),
	})
}

func (s *Service) clearAccessCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     CookieName,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure(c),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(1, 0),
		MaxAge:   -1,
	})
}

func (s *Service) clearRefreshCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     RefreshCookieName,
		Path:     refreshCookiePath,
		HttpOnly: true,
		Secure:   s.cookieSecure(c),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(1, 0),
		MaxAge:   -1,
	})
}

func (s *Service) clearCookie(c *gin.Context) {
	s.clearAccessCookie(c)
	s.clearRefreshCookie(c)
}

// cookieSecure resolves the Secure flag for auth-related cookies. Auto follows
// the actual request: TLS at the Go listener, or a trusted proxy reporting
// X-Forwarded-Proto=https.
func (s *Service) cookieSecure(c *gin.Context) bool {
	if !s.cfg.CookieSecureAuto {
		return s.cfg.CookieSecure
	}
	return c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}

func (s *Service) allowLogin(key string) bool {
	return s.allow(key, loginRate, loginBurst)
}

// allowTOTP is deliberately much stricter than allowLogin: a six-digit code
// has only a million values, so unlimited attempts inside the short MFA token
// lifetime would make brute force feasible.
func (s *Service) allowTOTP(key string) bool {
	return s.allow("totp:"+key, totpRate, totpBurst)
}

// allow implements a per-key token bucket. The map is shared by password,
// passkey and TOTP attempts; the key prefix keeps their budgets independent.
func (s *Service) allow(key string, rate, burst float64) bool {
	now := time.Now()
	s.loginMu.Lock()
	defer s.loginMu.Unlock()

	if len(s.loginClients) > 4096 {
		for k, bucket := range s.loginClients {
			if now.Sub(bucket.last) > time.Minute {
				delete(s.loginClients, k)
			}
		}
	}
	bucket := s.loginClients[key]
	if bucket == nil {
		bucket = &loginBucket{tokens: burst, last: now}
		s.loginClients[key] = bucket
	}
	if elapsed := now.Sub(bucket.last).Seconds(); elapsed > 0 {
		bucket.tokens += elapsed * rate
		if bucket.tokens > burst {
			bucket.tokens = burst
		}
	}
	bucket.last = now
	if bucket.tokens < 1 {
		return false
	}
	bucket.tokens--
	return true
}
