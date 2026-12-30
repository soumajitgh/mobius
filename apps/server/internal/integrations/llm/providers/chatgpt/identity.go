package chatgpt

import (
	"context"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"

	"github.com/golang-jwt/jwt/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

var ErrInvalidIdentity = errors.New("ChatGPT identity token could not be verified")

type identityClaims struct {
	jwt.RegisteredClaims
	Nonce           string `json:"nonce"`
	Email           string `json:"email"`
	AuthorizedParty string `json:"azp"`
}

func (c *Client) verifyIdentity(ctx context.Context, raw, clientID, nonce string) (identityClaims, error) {
	var claims identityClaims
	if !llm.ValidToken(raw) {
		return claims, ErrInvalidIdentity
	}
	_, err := jwt.ParseWithClaims(raw, &claims, func(token *jwt.Token) (any, error) {
		kid, ok := token.Header["kid"].(string)
		if !ok || kid == "" {
			return nil, ErrInvalidIdentity
		}
		return c.signingKey(ctx, kid)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(issuer),
		jwt.WithAudience(clientID), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if errors.Is(err, llm.ErrProviderUnavailable) {
		return identityClaims{}, llm.ErrProviderUnavailable
	}
	if err != nil || !llm.ValidToken(claims.Subject) ||
		((len(claims.Audience) > 1 || claims.AuthorizedParty != "") && claims.AuthorizedParty != clientID) ||
		(nonce != "" && subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(nonce)) != 1) {
		return identityClaims{}, ErrInvalidIdentity
	}
	return claims, nil
}

func (c *Client) signingKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, llm.ErrProviderUnavailable
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, llm.ErrProviderUnavailable
	}
	defer resp.Body.Close()
	var set struct {
		Keys []struct {
			ID  string `json:"kid"`
			Kty string `json:"kty"`
			Use string `json:"use"`
			Alg string `json:"alg"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, responseLimit)).Decode(&set) != nil {
		return nil, llm.ErrProviderUnavailable
	}
	for _, key := range set.Keys {
		if key.ID == kid && key.Kty == "RSA" && (key.Use == "" || key.Use == "sig") && (key.Alg == "" || key.Alg == "RS256") {
			return rsaKey(key.N, key.E)
		}
	}
	return nil, ErrInvalidIdentity
}

func rsaKey(n, e string) (*rsa.PublicKey, error) {
	modulusBytes, err := base64.RawURLEncoding.DecodeString(n)
	if err != nil || len(modulusBytes) < 256 || len(modulusBytes) > 1024 {
		return nil, ErrInvalidIdentity
	}
	exponentBytes, err := base64.RawURLEncoding.DecodeString(e)
	if err != nil || len(exponentBytes) == 0 || len(exponentBytes) > 4 {
		return nil, ErrInvalidIdentity
	}
	modulus := new(big.Int).SetBytes(modulusBytes)
	exponent := new(big.Int).SetBytes(exponentBytes).Int64()
	if modulus.BitLen() < 2048 || exponent < 3 || exponent > 1<<31-1 || exponent%2 == 0 {
		return nil, ErrInvalidIdentity
	}
	return &rsa.PublicKey{N: modulus, E: int(exponent)}, nil
}
