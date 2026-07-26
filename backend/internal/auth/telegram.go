package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"time"
)

// TelegramUser — данные пользователя из Telegram initData.
type TelegramUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
	PhotoURL  string `json:"photo_url"`
}

// ErrInvalidInitData возвращается при неверной подписи или устаревших данных.
var ErrInvalidInitData = errors.New("недействительные данные Telegram")

// TelegramInitDataTTL — максимальный возраст initData.
const TelegramInitDataTTL = 24 * time.Hour

// VerifyTelegramInitData проверяет подпись initData по алгоритму Telegram:
// ключ = HMAC("WebAppData", botToken), затем HMAC(ключ, отсортированные пары).
func VerifyTelegramInitData(initData, botToken string, now time.Time) (TelegramUser, error) {
	if botToken == "" {
		return TelegramUser{}, errors.New("токен бота Telegram не настроен")
	}
	values, err := url.ParseQuery(initData)
	if err != nil {
		return TelegramUser{}, ErrInvalidInitData
	}
	providedHash := values.Get("hash")
	if providedHash == "" {
		return TelegramUser{}, ErrInvalidInitData
	}

	pairs := make([]string, 0, len(values))
	for key := range values {
		if key == "hash" || key == "signature" {
			continue
		}
		pairs = append(pairs, key+"="+values.Get(key))
	}
	sort.Strings(pairs)

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	dataMAC := hmac.New(sha256.New, secretMAC.Sum(nil))
	dataMAC.Write([]byte(strings.Join(pairs, "\n")))
	expected := hex.EncodeToString(dataMAC.Sum(nil))

	if !hmac.Equal([]byte(expected), []byte(providedHash)) {
		return TelegramUser{}, ErrInvalidInitData
	}

	authDate, err := parseUnix(values.Get("auth_date"))
	if err != nil || now.Sub(authDate) > TelegramInitDataTTL || authDate.After(now.Add(time.Minute)) {
		return TelegramUser{}, ErrInvalidInitData
	}

	var user TelegramUser
	if err := json.Unmarshal([]byte(values.Get("user")), &user); err != nil || user.ID == 0 {
		return TelegramUser{}, ErrInvalidInitData
	}
	return user, nil
}

func parseUnix(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, ErrInvalidInitData
	}
	var seconds int64
	for _, c := range raw {
		if c < '0' || c > '9' {
			return time.Time{}, ErrInvalidInitData
		}
		seconds = seconds*10 + int64(c-'0')
	}
	return time.Unix(seconds, 0).UTC(), nil
}
