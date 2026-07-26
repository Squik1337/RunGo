// Package auth выдаёт и проверяет токены доступа, хеширует пароли и проверяет
// подпись Telegram initData.
package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// Ошибки уровня аутентификации.
var (
	ErrInvalidToken       = errors.New("недействительный токен")
	ErrInvalidCredentials = errors.New("неверные учётные данные")
)

// Времена жизни токенов.
const (
	AccessTokenTTL  = 15 * time.Minute
	RefreshTokenTTL = 30 * 24 * time.Hour
)

// TokenKind различает access- и refresh-токены, чтобы refresh нельзя было
// предъявить как access.
type TokenKind string

const (
	KindAccess  TokenKind = "access"
	KindRefresh TokenKind = "refresh"
)

// Tokens — пара токенов, отдаваемая клиенту.
type Tokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int
}

// Claims — полезная нагрузка токена RunGo.
type Claims struct {
	UserID string
	Kind   TokenKind
}

// Issuer подписывает и проверяет токены HMAC-SHA256.
type Issuer struct {
	secret []byte
	now    func() time.Time
}

// NewIssuer создаёт выпускающего токены. Пустой секрет недопустим.
func NewIssuer(secret string, now func() time.Time) (*Issuer, error) {
	if len(secret) < 16 {
		return nil, errors.New("секрет подписи должен быть не короче 16 символов")
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &Issuer{secret: []byte(secret), now: now}, nil
}

// Issue выпускает пару access/refresh для пользователя.
func (i *Issuer) Issue(userID string) (Tokens, error) {
	access, err := i.sign(userID, KindAccess, AccessTokenTTL)
	if err != nil {
		return Tokens{}, err
	}
	refresh, err := i.sign(userID, KindRefresh, RefreshTokenTTL)
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresIn:    int(AccessTokenTTL.Seconds()),
	}, nil
}

func (i *Issuer) sign(userID string, kind TokenKind, ttl time.Duration) (string, error) {
	now := i.now()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":  userID,
		"kind": string(kind),
		"iat":  now.Unix(),
		"exp":  now.Add(ttl).Unix(),
	})
	signed, err := token.SignedString(i.secret)
	if err != nil {
		return "", fmt.Errorf("не удалось подписать токен: %w", err)
	}
	return signed, nil
}

// Parse проверяет подпись, срок действия и тип токена.
func (i *Issuer) Parse(raw string, kind TokenKind) (Claims, error) {
	parsed, err := jwt.Parse(raw, func(*jwt.Token) (any, error) { return i.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithTimeFunc(i.now),
	)
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return Claims{}, ErrInvalidToken
	}
	userID, ok := claims["sub"].(string)
	if !ok || userID == "" {
		return Claims{}, ErrInvalidToken
	}
	if got, ok := claims["kind"].(string); !ok || TokenKind(got) != kind {
		return Claims{}, ErrInvalidToken
	}
	return Claims{UserID: userID, Kind: kind}, nil
}

// HashPassword возвращает bcrypt-хеш пароля.
func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", errors.New("пароль должен быть не короче 8 символов")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("не удалось хешировать пароль: %w", err)
	}
	return string(hash), nil
}

// VerifyPassword сравнивает пароль с хешем.
func VerifyPassword(hash, password string) error {
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return ErrInvalidCredentials
	}
	return nil
}
