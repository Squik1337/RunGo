package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

const secret = "unit-test-secret-value"

var now = time.Date(2026, 7, 26, 9, 0, 0, 0, time.UTC)

func newTestIssuer(t *testing.T, at time.Time) *Issuer {
	t.Helper()
	issuer, err := NewIssuer(secret, func() time.Time { return at })
	if err != nil {
		t.Fatalf("не удалось создать issuer: %v", err)
	}
	return issuer
}

func TestNewIssuerRejectsWeakSecret(t *testing.T) {
	if _, err := NewIssuer("short", nil); err == nil {
		t.Fatal("короткий секрет должен отклоняться")
	}
	issuer, err := NewIssuer(secret, nil)
	if err != nil {
		t.Fatalf("ошибка: %v", err)
	}
	if issuer.now == nil {
		t.Fatal("функция времени должна подставляться по умолчанию")
	}
}

func TestIssueAndParse(t *testing.T) {
	issuer := newTestIssuer(t, now)
	tokens, err := issuer.Issue("user-1")
	if err != nil {
		t.Fatalf("выпуск токенов: %v", err)
	}
	if tokens.ExpiresIn != int(AccessTokenTTL.Seconds()) {
		t.Fatalf("expires_in = %d", tokens.ExpiresIn)
	}

	claims, err := issuer.Parse(tokens.AccessToken, KindAccess)
	if err != nil {
		t.Fatalf("разбор access: %v", err)
	}
	if claims.UserID != "user-1" || claims.Kind != KindAccess {
		t.Fatalf("claims = %+v", claims)
	}
	if _, err := issuer.Parse(tokens.RefreshToken, KindRefresh); err != nil {
		t.Fatalf("разбор refresh: %v", err)
	}
	// Тип токена подменять нельзя.
	if _, err := issuer.Parse(tokens.RefreshToken, KindAccess); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("refresh как access: %v", err)
	}
}

func TestParseRejectsForeignSignatureAndExpiry(t *testing.T) {
	tokens, err := newTestIssuer(t, now).Issue("user-1")
	if err != nil {
		t.Fatalf("выпуск токенов: %v", err)
	}

	other, err := NewIssuer("another-secret-value", func() time.Time { return now })
	if err != nil {
		t.Fatalf("issuer: %v", err)
	}
	if _, err := other.Parse(tokens.AccessToken, KindAccess); !errors.Is(err, ErrInvalidToken) {
		t.Fatal("токен, подписанный другим секретом, должен отклоняться")
	}

	later := newTestIssuer(t, now.Add(AccessTokenTTL+time.Minute))
	if _, err := later.Parse(tokens.AccessToken, KindAccess); !errors.Is(err, ErrInvalidToken) {
		t.Fatal("истёкший токен должен отклоняться")
	}
	if _, err := later.Parse("не-токен", KindAccess); !errors.Is(err, ErrInvalidToken) {
		t.Fatal("мусор вместо токена должен отклоняться")
	}
}

func TestPasswordHashing(t *testing.T) {
	if _, err := HashPassword("1234"); err == nil {
		t.Fatal("короткий пароль должен отклоняться")
	}
	hash, err := HashPassword("correct-horse")
	if err != nil {
		t.Fatalf("хеширование: %v", err)
	}
	if strings.Contains(hash, "correct-horse") {
		t.Fatal("хеш не должен содержать пароль")
	}
	if err := VerifyPassword(hash, "correct-horse"); err != nil {
		t.Fatalf("проверка пароля: %v", err)
	}
	if err := VerifyPassword(hash, "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("неверный пароль: %v", err)
	}
}

// signInitData собирает initData с корректной подписью Telegram.
func signInitData(t *testing.T, botToken string, values url.Values) string {
	t.Helper()
	pairs := make([]string, 0, len(values))
	for key := range values {
		pairs = append(pairs, key+"="+values.Get(key))
	}
	sort.Strings(pairs)

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	mac := hmac.New(sha256.New, secretMAC.Sum(nil))
	mac.Write([]byte(strings.Join(pairs, "\n")))

	out := url.Values{}
	for key := range values {
		out.Set(key, values.Get(key))
	}
	out.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	return out.Encode()
}

func userJSON(t *testing.T, id int64, username string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"id": id, "username": username, "first_name": "Тест"})
	if err != nil {
		t.Fatalf("сериализация user: %v", err)
	}
	return string(raw)
}

func TestVerifyTelegramInitData(t *testing.T) {
	const botToken = "424242:AAH-test-token"
	valid := url.Values{
		"auth_date": {strconv.FormatInt(now.Unix(), 10)},
		"query_id":  {"AAHxyz"},
		"user":      {userJSON(t, 777, "runner")},
	}

	user, err := VerifyTelegramInitData(signInitData(t, botToken, valid), botToken, now)
	if err != nil {
		t.Fatalf("проверка подписи: %v", err)
	}
	if user.ID != 777 || user.Username != "runner" {
		t.Fatalf("данные пользователя = %+v", user)
	}
}

func TestVerifyTelegramInitDataRejects(t *testing.T) {
	const botToken = "424242:AAH-test-token"
	base := func(authDate time.Time, user string) url.Values {
		return url.Values{
			"auth_date": {strconv.FormatInt(authDate.Unix(), 10)},
			"user":      {user},
		}
	}
	validUser := userJSON(t, 777, "runner")

	cases := []struct {
		name     string
		initData string
		token    string
	}{
		{"чужой токен бота", signInitData(t, "999:other", base(now, validUser)), botToken},
		{"без подписи", base(now, validUser).Encode(), botToken},
		{"устаревшие данные", signInitData(t, botToken, base(now.Add(-48*time.Hour), validUser)), botToken},
		{"дата из будущего", signInitData(t, botToken, base(now.Add(time.Hour), validUser)), botToken},
		{"нечисловая дата", signInitData(t, botToken, url.Values{"auth_date": {"вчера"}, "user": {validUser}}), botToken},
		{"без даты", signInitData(t, botToken, url.Values{"user": {validUser}}), botToken},
		{"битый user", signInitData(t, botToken, base(now, "{")), botToken},
		{"user без id", signInitData(t, botToken, base(now, `{"username":"x"}`)), botToken},
		{"подменённая подпись", strings.Replace(signInitData(t, botToken, base(now, validUser)), "hash=", "hash=00", 1), botToken},
	}
	for _, c := range cases {
		if _, err := VerifyTelegramInitData(c.initData, c.token, now); !errors.Is(err, ErrInvalidInitData) {
			t.Fatalf("%s: err = %v, ожидался ErrInvalidInitData", c.name, err)
		}
	}

	if _, err := VerifyTelegramInitData("auth_date=1&hash=x", "", now); err == nil {
		t.Fatal("без токена бота проверка должна возвращать ошибку конфигурации")
	}
}
