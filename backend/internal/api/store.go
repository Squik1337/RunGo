package api

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Squik1337/RunGo/backend/internal/duel"
	"github.com/Squik1337/RunGo/backend/internal/geo"
	"github.com/Squik1337/RunGo/backend/internal/territory"
)

// Ошибки слоя данных.
var (
	ErrNotFound = errors.New("не найдено")
	ErrConflict = errors.New("нарушение уникальности")
)

// User — пользователь и его агрегаты для рейтинга.
type User struct {
	ID           string
	Email        string
	PasswordHash string
	Username     string
	TelegramID   int64
	AvatarURL    string
	TotalAreaM2  float64
	DuelWins     int
	RunsLast7Day int
	IsPro        bool
}

// Run — пробежка в состоянии записи или уже обработанная.
type Run struct {
	ID              string
	UserID          string
	ClientRunID     string
	Status          string
	StartedAt       time.Time
	FinishedAt      *time.Time
	Source          string
	Points          []geo.Point
	DistanceM       float64
	DurationS       float64
	AvgPaceSPerKM   float64
	MaxSpeedMPS     float64
	ElevationGainM  float64
	AvgHeartRate    int
	AvgCadence      int
	CapturedAreaM2  float64
	IsSuspicious    bool
	AntiCheatReason string
}

// Capture — запись в журнале захватов, нужна и для истории, и для лимита
// бесплатного тарифа.
type Capture struct {
	TerritoryID         string
	FromUserID          string
	ToUserID            string
	RunID               string
	PerimeterCoveredPct float64
	CapturedAt          time.Time
}

// BBox — географический прямоугольник запроса территорий.
type BBox struct {
	MinLon float64
	MinLat float64
	MaxLon float64
	MaxLat float64
}

// Contains сообщает, попадает ли точка в прямоугольник.
func (b BBox) Contains(p geo.Point) bool {
	return p.Lon >= b.MinLon && p.Lon <= b.MaxLon && p.Lat >= b.MinLat && p.Lat <= b.MaxLat
}

// Store — контракт слоя данных: PostgreSQL/PostGIS в продакшене и MemoryStore
// в тестах и локальном запуске.
type Store interface {
	CreateUser(ctx context.Context, user User) (User, error)
	User(ctx context.Context, id string) (User, error)
	UserByEmail(ctx context.Context, email string) (User, error)
	UserByTelegramID(ctx context.Context, telegramID int64) (User, error)
	AddCapturedArea(ctx context.Context, userID string, areaM2 float64) error
	AddDuelWin(ctx context.Context, userID string) error
	Leaderboard(ctx context.Context, limit int) ([]User, error)
	UserByUsername(ctx context.Context, username string) (User, error)

	CreateRun(ctx context.Context, run Run) (Run, error)
	Run(ctx context.Context, id string) (Run, error)
	RunByClientID(ctx context.Context, userID, clientRunID string) (Run, error)
	AppendPoints(ctx context.Context, runID string, points []geo.Point) (int, error)
	FinishRun(ctx context.Context, run Run) error

	TerritoriesInBBox(ctx context.Context, bbox BBox) ([]territory.Territory, error)
	SaveTerritory(ctx context.Context, t territory.Territory) (string, error)
	ReplaceOwner(ctx context.Context, territoryID, newOwnerID string, capturedAt, expiresAt time.Time) error
	ExtendTerritory(ctx context.Context, territoryID string, expiresAt time.Time) error
	RecordCapture(ctx context.Context, capture Capture) error
	CapturesSince(ctx context.Context, userID string, since time.Time) (int, error)

	CreateDuel(ctx context.Context, d duel.Duel) (duel.Duel, error)
	Duel(ctx context.Context, id string) (duel.Duel, error)
	UpdateDuel(ctx context.Context, d duel.Duel) error
	DuelsForUser(ctx context.Context, userID string, status duel.Status) ([]duel.Duel, error)
}

// MemoryStore — потокобезопасное хранилище в памяти.
type MemoryStore struct {
	mu          sync.RWMutex
	users       map[string]User
	runs        map[string]Run
	territories map[string]territory.Territory
	duels       map[string]duel.Duel
	captures    []Capture
	seq         int
}

// NewMemoryStore создаёт пустое хранилище.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users:       map[string]User{},
		runs:        map[string]Run{},
		territories: map[string]territory.Territory{},
		duels:       map[string]duel.Duel{},
	}
}

func (s *MemoryStore) nextID(prefix string) string {
	s.seq++
	return prefix + "-" + strconv.Itoa(s.seq)
}

// CreateUser добавляет пользователя, проверяя уникальность email, username и
// Telegram ID.
func (s *MemoryStore) CreateUser(_ context.Context, user User) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.users {
		sameEmail := user.Email != "" && strings.EqualFold(u.Email, user.Email)
		sameTelegram := user.TelegramID != 0 && u.TelegramID == user.TelegramID
		if sameEmail || sameTelegram || u.Username == user.Username {
			return User{}, ErrConflict
		}
	}
	user.ID = s.nextID("user")
	s.users[user.ID] = user
	return user, nil
}

// User возвращает пользователя по идентификатору.
func (s *MemoryStore) User(_ context.Context, id string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[id]
	if !ok {
		return User{}, ErrNotFound
	}
	return u, nil
}

// UserByEmail ищет пользователя по email без учёта регистра.
func (s *MemoryStore) UserByEmail(_ context.Context, email string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.users {
		if u.Email != "" && strings.EqualFold(u.Email, email) {
			return u, nil
		}
	}
	return User{}, ErrNotFound
}

// UserByTelegramID ищет пользователя по Telegram ID.
func (s *MemoryStore) UserByTelegramID(_ context.Context, telegramID int64) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.users {
		if u.TelegramID == telegramID && telegramID != 0 {
			return u, nil
		}
	}
	return User{}, ErrNotFound
}

// AddCapturedArea увеличивает суммарную площадь пользователя.
func (s *MemoryStore) AddCapturedArea(_ context.Context, userID string, areaM2 float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[userID]
	if !ok {
		return ErrNotFound
	}
	u.TotalAreaM2 += areaM2
	s.users[userID] = u
	return nil
}

// AddDuelWin увеличивает счётчик побед в дуэлях.
func (s *MemoryStore) AddDuelWin(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[userID]
	if !ok {
		return ErrNotFound
	}
	u.DuelWins++
	s.users[userID] = u
	return nil
}

// UserByUsername ищет пользователя по имени.
func (s *MemoryStore) UserByUsername(_ context.Context, username string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.users {
		if u.Username == username {
			return u, nil
		}
	}
	return User{}, ErrNotFound
}

// Leaderboard возвращает пользователей, отсортированных по рейтингу.
func (s *MemoryStore) Leaderboard(_ context.Context, limit int) ([]User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]User, 0, len(s.users))
	for _, u := range s.users {
		u.RunsLast7Day = s.runsSince(u.ID, time.Now().UTC().Add(-7*24*time.Hour))
		out = append(out, u)
	}
	sortByScoreDesc(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// runsSince считает завершённые пробежки пользователя; вызывается под замком.
func (s *MemoryStore) runsSince(userID string, since time.Time) int {
	count := 0
	for _, r := range s.runs {
		if r.UserID == userID && r.Status == "finished" && r.FinishedAt != nil && r.FinishedAt.After(since) {
			count++
		}
	}
	return count
}

// CreateRun сохраняет новую пробежку и присваивает ей идентификатор.
func (s *MemoryStore) CreateRun(_ context.Context, run Run) (Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run.ID = s.nextID("run")
	s.runs[run.ID] = run
	return run, nil
}

// RunByClientID ищет пробежку по клиентскому идентификатору (идемпотентность).
func (s *MemoryStore) RunByClientID(_ context.Context, userID, clientRunID string) (Run, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.runs {
		if r.UserID == userID && r.ClientRunID == clientRunID {
			return r, nil
		}
	}
	return Run{}, ErrNotFound
}

// Run возвращает пробежку по идентификатору вместе с точками.
func (s *MemoryStore) Run(_ context.Context, id string) (Run, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.runs[id]
	if !ok {
		return Run{}, ErrNotFound
	}
	return r, nil
}

// AppendPoints добавляет точки, игнорируя дубликаты по времени.
func (s *MemoryStore) AppendPoints(_ context.Context, runID string, points []geo.Point) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.runs[runID]
	if !ok {
		return 0, ErrNotFound
	}
	seen := make(map[float64]bool, len(r.Points))
	for _, p := range r.Points {
		seen[p.TimeS] = true
	}
	accepted := 0
	for _, p := range points {
		if seen[p.TimeS] {
			continue
		}
		seen[p.TimeS] = true
		r.Points = append(r.Points, p)
		accepted++
	}
	s.runs[runID] = r
	return accepted, nil
}

// FinishRun сохраняет метрики и итоговый статус пробежки.
func (s *MemoryStore) FinishRun(_ context.Context, run Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, ok := s.runs[run.ID]
	if !ok {
		return ErrNotFound
	}
	run.Points = stored.Points
	s.runs[run.ID] = run
	return nil
}

// TerritoriesInBBox возвращает территории, контур которых пересекает
// прямоугольник (в PostgreSQL — GIST-индекс и ST_Intersects).
func (s *MemoryStore) TerritoriesInBBox(_ context.Context, bbox BBox) ([]territory.Territory, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []territory.Territory
	for _, t := range s.territories {
		for _, p := range t.Polygon.Ring {
			if bbox.Contains(p) {
				out = append(out, t)
				break
			}
		}
	}
	return out, nil
}

// SaveTerritory сохраняет новую территорию и возвращает её идентификатор.
func (s *MemoryStore) SaveTerritory(_ context.Context, t territory.Territory) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.ID == "" {
		t.ID = s.nextID("terr")
	}
	s.territories[t.ID] = t
	return t.ID, nil
}

// ReplaceOwner меняет владельца территории при перезахвате.
func (s *MemoryStore) ReplaceOwner(_ context.Context, territoryID, newOwnerID string, capturedAt, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.territories[territoryID]
	if !ok {
		return ErrNotFound
	}
	t.OwnerID = newOwnerID
	t.CapturedAt = capturedAt
	t.ExpiresAt = expiresAt
	s.territories[territoryID] = t
	return nil
}

// ExtendTerritory продлевает срок удержания территории.
func (s *MemoryStore) ExtendTerritory(_ context.Context, territoryID string, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.territories[territoryID]
	if !ok {
		return ErrNotFound
	}
	t.ExpiresAt = expiresAt
	s.territories[territoryID] = t
	return nil
}

// RecordCapture добавляет запись в журнал захватов.
func (s *MemoryStore) RecordCapture(_ context.Context, capture Capture) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.territories[capture.TerritoryID]; !ok {
		return ErrNotFound
	}
	s.captures = append(s.captures, capture)
	return nil
}

// CapturesSince считает захваты пользователя за период (лимит free-тарифа).
func (s *MemoryStore) CapturesSince(_ context.Context, userID string, since time.Time) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := 0
	for _, c := range s.captures {
		if c.ToUserID == userID && !c.CapturedAt.Before(since) {
			count++
		}
	}
	return count, nil
}

// CreateDuel сохраняет новый вызов.
func (s *MemoryStore) CreateDuel(_ context.Context, d duel.Duel) (duel.Duel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d.ID = s.nextID("duel")
	s.duels[d.ID] = d
	return d, nil
}

// Duel возвращает дуэль по идентификатору.
func (s *MemoryStore) Duel(_ context.Context, id string) (duel.Duel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.duels[id]
	if !ok {
		return duel.Duel{}, ErrNotFound
	}
	return d, nil
}

// UpdateDuel перезаписывает состояние дуэли.
func (s *MemoryStore) UpdateDuel(_ context.Context, d duel.Duel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.duels[d.ID]; !ok {
		return ErrNotFound
	}
	s.duels[d.ID] = d
	return nil
}

// DuelsForUser возвращает дуэли пользователя, новые сверху. Пустой status
// означает выборку без фильтра.
func (s *MemoryStore) DuelsForUser(_ context.Context, userID string, status duel.Status) ([]duel.Duel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []duel.Duel
	for _, d := range s.duels {
		if !d.IsParticipant(userID) || (status != "" && d.Status != status) {
			continue
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func sortByScoreDesc(items []User) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && ScoreOf(items[j]) > ScoreOf(items[j-1]); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// ScoreOf считает рейтинг пользователя по правилам territory.
func ScoreOf(u User) float64 {
	return territory.Score(territory.Stats{
		TotalAreaM2:  u.TotalAreaM2,
		DuelWins:     u.DuelWins,
		RunsLast7Day: u.RunsLast7Day,
	})
}
