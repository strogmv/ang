package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"time"

	"github.com/example/blog/internal/config"
)

// SessionHandle names one signed-in session without being a credential for
// it: a one-way hash of the session's refresh token. The operation that issues
// a session can work it out from the refresh token it issued; every request of
// the session finds it in reqctx.AuthSessionHandle. Pass it to EndSession to
// end exactly that session.
func SessionHandle(refreshToken string) string {
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("session-handle:" + refreshToken))
	return hex.EncodeToString(sum[:16])
}

var sessionEnder func(ctx context.Context, userID, handle string) (bool, error)

// RegisterSessionEnder is called by the HTTP transport, which owns the
// session store.
func RegisterSessionEnder(fn func(ctx context.Context, userID, handle string) (bool, error)) {
	sessionEnder = fn
}

var sessionProbe func(ctx context.Context, userID, handle string) (bool, error)

// RegisterSessionProbe is called by the HTTP transport (see SessionLive).
func RegisterSessionProbe(fn func(ctx context.Context, userID, handle string) (bool, error)) {
	sessionProbe = fn
}

// SessionLive reports whether the session of userID that handle names still
// admits requests: not ended (signed out, ended elsewhere, revoked), not past
// its deadlines.
func SessionLive(ctx context.Context, userID, handle string) (bool, error) {
	if sessionProbe == nil {
		return false, fmt.Errorf("auth: no session store to look the session up in")
	}
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(handle) == "" {
		return false, nil
	}
	return sessionProbe(ctx, userID, handle)
}

// EndSession ends the one session of userID that handle names, presented as a
// cookie or as a header. It reports whether such a session was found; the
// other sessions of the user go on.
func EndSession(ctx context.Context, userID, handle string) (bool, error) {
	if sessionEnder == nil {
		return false, fmt.Errorf("auth: no session store to end the session in")
	}
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(handle) == "" {
		return false, nil
	}
	return sessionEnder(ctx, userID, handle)
}

// IssueAccessToken builds and signs an access JWT.
// Optional extra is a single map[string]string of additional claims (e.g. {"locale": "ru", "timezone": "Europe/Moscow"}).
func IssueAccessToken(cfg *config.Config, userID, companyID string, roles, perms []string, extra ...map[string]string) (string, error) {
	claims := buildClaims(cfg, userID, companyID, roles, perms, "access")
	if len(extra) > 0 {
		for k, v := range extra[0] {
			if v != "" {
				claims[k] = v
			}
		}
	}
	return signToken(cfg, claims, cfg.JWTAccessTTL)
}

// IssueRefreshToken builds and signs a refresh JWT.
func IssueRefreshToken(cfg *config.Config, userID string) (string, error) {
	claims := buildClaims(cfg, userID, "", nil, nil, "refresh")
	claims["jti"] = randomTokenID()
	return signToken(cfg, claims, cfg.JWTRefreshTTL)
}

func buildClaims(cfg *config.Config, userID, companyID string, roles, perms []string, tokenType string) map[string]any {
	now := time.Now().Unix()
	claims := map[string]any{
		"iat": now,
		"nbf": now,
		"typ": tokenType,
	}
	if cfg.JWTIssuer != "" {
		claims["iss"] = cfg.JWTIssuer
	}
	if cfg.JWTAudience != "" {
		claims["aud"] = cfg.JWTAudience
	}
	if userID != "" {
		claims[""] = userID
	}
	if companyID != "" {
		claims[""] = companyID
	}
	if len(roles) > 0 {
		claims[""] = roles
	}
	if len(perms) > 0 {
		claims[""] = perms
	}
	return claims
}

func signToken(cfg *config.Config, claims map[string]any, ttl string) (string, error) {
	dur, err := time.ParseDuration(ttl)
	if err != nil || dur <= 0 {
		dur = 15 * time.Minute
	}
	claims["exp"] = time.Now().Add(dur).Unix()

	header := map[string]any{
		"alg": cfg.JWTAlg,
		"typ": "JWT",
	}
	headerJSON, _ := json.Marshal(header)
	payloadJSON, _ := json.Marshal(claims)
	enc := base64.RawURLEncoding
	unsigned := enc.EncodeToString(headerJSON) + "." + enc.EncodeToString(payloadJSON)
	hash := sha256.Sum256([]byte(unsigned))

	switch cfg.JWTAlg {
	case "RS256":
		priv, err := parseRSAPrivateKey(cfg.JWTPrivateKey)
		if err != nil {
			return "", err
		}
		sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, hash[:])
		if err != nil {
			return "", err
		}
		return unsigned + "." + enc.EncodeToString(sig), nil
	case "ES256":
		priv, err := parseECPrivateKey(cfg.JWTPrivateKey)
		if err != nil {
			return "", err
		}
		r, s, err := ecdsa.Sign(rand.Reader, priv, hash[:])
		if err != nil {
			return "", err
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		return unsigned + "." + enc.EncodeToString(sig), nil
	case "HS256":
		key := []byte(cfg.JWTPrivateKey)
		if len(key) == 0 {
			key = []byte(cfg.JWTPublicKey)
		}
		if len(key) == 0 {
			return "", fmt.Errorf("JWT_PRIVATE_KEY is required for HS256")
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(unsigned))
		sig := mac.Sum(nil)
		return unsigned + "." + enc.EncodeToString(sig), nil
	default:
		return "", fmt.Errorf("unsupported JWT algorithm")
	}
}

func parseRSAPrivateKey(pemStr string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, fmt.Errorf("invalid PEM")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("not RSA private key")
	}
	return rsaKey, nil
}

func parseECPrivateKey(pemStr string) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, fmt.Errorf("invalid PEM")
	}
	if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	ecKey, ok := key.(*ecdsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("not EC private key")
	}
	return ecKey, nil
}

func randomTokenID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
