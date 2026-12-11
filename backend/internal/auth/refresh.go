package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"manga-reader/internal/config"
	"manga-reader/internal/ent"
	"manga-reader/internal/ent/refreshtoken"
	"manga-reader/internal/httpx"
)

const (
	// RefreshCookieName carries the opaque refresh token. It is scoped to the
	// auth endpoints because image/SSE/download requests only need the
	// short-lived access-token cookie.
	RefreshCookieName = "manga_reader_refresh"
	refreshCookiePath = "/api/auth"
	refreshTokenBytes = 32
)

var ErrInvalidRefreshToken = errors.New("invalid refresh token")

type sessionTokens struct {
	user           *ent.User
	accessToken    string
	accessExpires  time.Time
	refreshToken   string
	refreshExpires time.Time
}

func newRefreshToken() (string, error) {
	buf := make([]byte, refreshTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate refresh token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func refreshTokenHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// issueSession mints an access token and persists a new opaque refresh token.
// The refresh token is returned once and only its hash reaches the database.
func (s *Service) issueSession(ctx context.Context, u *ent.User) (sessionTokens, error) {
	access, accessExpires, err := s.tokens.issue(u.ID, u.Username, u.Role, u.TokenVersion)
	if err != nil {
		return sessionTokens{}, err
	}
	refresh, err := newRefreshToken()
	if err != nil {
		return sessionTokens{}, err
	}
	refreshExpires := time.Now().Add(s.cfg.JWTRefreshExpiresIn)
	// Keep repeated logins from accumulating expired rows for this account.
	if _, err := s.db.RefreshToken.Delete().
		Where(refreshtoken.UserIDEQ(u.ID), refreshtoken.ExpiresAtLT(time.Now())).
		Exec(ctx); err != nil {
		return sessionTokens{}, fmt.Errorf("clean expired refresh tokens: %w", err)
	}
	if _, err := s.db.RefreshToken.Create().
		SetUserID(u.ID).
		SetTokenHash(refreshTokenHash(refresh)).
		SetTokenVersion(u.TokenVersion).
		SetExpiresAt(refreshExpires).
		Save(ctx); err != nil {
		return sessionTokens{}, fmt.Errorf("store refresh token: %w", err)
	}
	return sessionTokens{
		user:           u,
		accessToken:    access,
		accessExpires:  accessExpires,
		refreshToken:   refresh,
		refreshExpires: refreshExpires,
	}, nil
}

// rotateRefreshToken validates a refresh token and replaces it atomically. A
// concurrent replay loses the delete compare-and-set and cannot mint a second
// session, including when multiple API instances share PostgreSQL.
func (s *Service) rotateRefreshToken(ctx context.Context, raw string) (sessionTokens, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return sessionTokens{}, ErrInvalidRefreshToken
	}
	hash := refreshTokenHash(raw)
	tx, err := s.db.Tx(ctx)
	if err != nil {
		return sessionTokens{}, fmt.Errorf("start refresh transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	row, err := tx.RefreshToken.Query().
		Where(refreshtoken.TokenHashEQ(hash)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return sessionTokens{}, ErrInvalidRefreshToken
		}
		return sessionTokens{}, fmt.Errorf("read refresh token: %w", err)
	}
	if !row.ExpiresAt.After(time.Now()) {
		return sessionTokens{}, ErrInvalidRefreshToken
	}
	u, err := tx.User.Get(ctx, row.UserID)
	if err != nil {
		if ent.IsNotFound(err) {
			return sessionTokens{}, ErrInvalidRefreshToken
		}
		return sessionTokens{}, fmt.Errorf("read refresh user: %w", err)
	}
	if u.Status != config.StatusActive || u.TokenVersion != row.TokenVersion {
		return sessionTokens{}, ErrInvalidRefreshToken
	}

	access, accessExpires, err := s.tokens.issue(u.ID, u.Username, u.Role, u.TokenVersion)
	if err != nil {
		return sessionTokens{}, err
	}
	refresh, err := newRefreshToken()
	if err != nil {
		return sessionTokens{}, err
	}
	refreshExpires := time.Now().Add(s.cfg.JWTRefreshExpiresIn)

	n, err := tx.RefreshToken.Delete().
		Where(refreshtoken.IDEQ(row.ID), refreshtoken.TokenHashEQ(hash)).
		Exec(ctx)
	if err != nil {
		return sessionTokens{}, fmt.Errorf("consume refresh token: %w", err)
	}
	if n != 1 {
		return sessionTokens{}, ErrInvalidRefreshToken
	}
	if _, err := tx.RefreshToken.Create().
		SetUserID(u.ID).
		SetTokenHash(refreshTokenHash(refresh)).
		SetTokenVersion(u.TokenVersion).
		SetExpiresAt(refreshExpires).
		Save(ctx); err != nil {
		return sessionTokens{}, fmt.Errorf("store rotated refresh token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return sessionTokens{}, fmt.Errorf("commit refresh rotation: %w", err)
	}
	return sessionTokens{
		user:           u,
		accessToken:    access,
		accessExpires:  accessExpires,
		refreshToken:   refresh,
		refreshExpires: refreshExpires,
	}, nil
}

func (s *Service) handleRefresh(c *gin.Context) {
	raw, err := s.refreshTokenFromRequest(c)
	if err != nil {
		s.clearCookie(c)
		httpx.JSON(c, http.StatusUnauthorized, gin.H{"error": "invalid or expired refresh token"})
		return
	}
	tokens, err := s.rotateRefreshToken(c.Request.Context(), raw)
	if err != nil {
		if errors.Is(err, ErrInvalidRefreshToken) {
			s.clearCookie(c)
			httpx.JSON(c, http.StatusUnauthorized, gin.H{"error": "invalid or expired refresh token"})
		} else {
			httpx.JSON(c, http.StatusInternalServerError, gin.H{"error": "refresh failed"})
		}
		return
	}
	s.setSessionCookies(c, tokens)
	httpx.JSON(c, http.StatusOK, s.sessionResponse(tokens, tokens.user))
}

// refreshTokenFromRequest accepts the HttpOnly cookie used by browsers and a
// JSON refresh_token for non-browser API clients.
func (s *Service) refreshTokenFromRequest(c *gin.Context) (string, error) {
	if cookie, err := c.Cookie(RefreshCookieName); err == nil && strings.TrimSpace(cookie) != "" {
		return strings.TrimSpace(cookie), nil
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var body struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := httpx.BindJSON(c, &body); err != nil {
		return "", ErrInvalidRefreshToken
	}
	return strings.TrimSpace(body.RefreshToken), nil
}
