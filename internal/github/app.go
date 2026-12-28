package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const (
	// GitHub refuses an exp more than 10 minutes ahead and recommends an iat 60
	// seconds in the past, against clock drift.
	jwtLife  = 9 * time.Minute
	jwtDrift = time.Minute
	// tokenMargin renews an installation token before it expires.
	tokenMargin = 5 * time.Minute
)

// parseKey reads the PEM file that GitHub generates for an App. Errors never
// include the content.
func parseKey(text []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(text)
	if block == nil {
		return nil, errors.New("the private key is not in PEM format")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if key, ok := parsed.(*rsa.PrivateKey); err == nil && ok {
		return key, nil
	}
	return nil, errors.New("the private key is not a valid RSA key")
}

// signJWT returns the token that identifies the App itself.
func signJWT(key *rsa.PrivateKey, clientID string, now time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{
		"iss": clientID,
		"iat": now.Add(-jwtDrift).Unix(),
		"exp": now.Add(jwtLife).Unix(),
	})
	if err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	unsigned := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(claims)
	sum := sha256.Sum256([]byte(unsigned))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", errors.New("signing the App token failed")
	}
	return unsigned + "." + encode(signature), nil
}

type installationToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// token returns an installation token that can only write contents and pull
// requests of one repository. Two callers may ask for one at the same time,
// which is harmless.
func (c *Client) token(ctx context.Context, repo string) (string, error) {
	c.mu.Lock()
	cached := c.tokens[repo]
	c.mu.Unlock()
	if cached.Token != "" && c.now().Add(tokenMargin).Before(cached.ExpiresAt) {
		return cached.Token, nil
	}

	jwt, err := c.jwt(c.now())
	if err != nil {
		return "", err
	}
	request := map[string]any{
		"repositories": []string{repo},
		"permissions":  map[string]string{"contents": "write", "pull_requests": "write"},
	}
	var fresh installationToken
	path := fmt.Sprintf("/app/installations/%d/access_tokens", c.installation)
	if err := c.send(ctx, http.MethodPost, path, jwt, request, &fresh); err != nil {
		return "", fmt.Errorf("getting an installation token: %w", err)
	}
	if fresh.Token == "" {
		return "", errors.New("getting an installation token: the answer has no token")
	}
	c.mu.Lock()
	c.tokens[repo] = fresh
	c.mu.Unlock()
	return fresh.Token, nil
}

// forget drops a token that GitHub refused, unless it was already replaced.
func (c *Client) forget(repo, token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tokens[repo].Token == token {
		delete(c.tokens, repo)
	}
}
