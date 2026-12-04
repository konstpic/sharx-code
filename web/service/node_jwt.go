package service

import (
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/node/auth"
)

type nodeJWTCacheEntry struct {
	token      string
	validUntil time.Time
}

var (
	nodeJWTMu    sync.Mutex
	nodeJWTCache = map[int]nodeJWTCacheEntry{}
)

func (s *NodeService) signNodeJWT(_ *model.Node) (string, error) {
	pairing := &PanelPairingService{}
	authSecret, err := pairing.GetAuthSecret()
	if err != nil {
		return "", err
	}
	return signNodeJWTWithSecret(authSecret)
}

func signNodeJWTWithSecret(authSecret string) (string, error) {
	claims := jwt.MapClaims{
		"iss": auth.JWTIssuer,
		"aud": auth.JWTAudience,
		"exp": time.Now().Add(3 * time.Minute).Unix(),
		"iat": time.Now().Unix(),
	}
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return t.SignedString([]byte(authSecret))
}

// bearerTokenForNode returns the Bearer JWT for panel → node requests.
func (s *NodeService) bearerTokenForNode(node *model.Node) (string, error) {
	if node.Id == 0 {
		return s.signNodeJWT(node)
	}
	now := time.Now()
	nodeJWTMu.Lock()
	if e, ok := nodeJWTCache[node.Id]; ok && now.Before(e.validUntil) {
		tok := e.token
		nodeJWTMu.Unlock()
		return tok, nil
	}
	nodeJWTMu.Unlock()

	tok, err := s.signNodeJWT(node)
	if err != nil {
		return "", err
	}

	nodeJWTMu.Lock()
	nodeJWTCache[node.Id] = nodeJWTCacheEntry{token: tok, validUntil: now.Add(90 * time.Second)}
	nodeJWTMu.Unlock()
	return tok, nil
}
