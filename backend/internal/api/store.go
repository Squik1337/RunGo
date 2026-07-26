package api

import (
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/Squik1337/RunGo/backend/internal/geo"
	"github.com/Squik1337/RunGo/backend/internal/territory"
)

// ErrNotFound возвращается хранилищем, если сущность не найдена.
var ErrNotFound = errors.New("не найдено")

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
	CapturedAreaM2  float64
	IsSuspicious    bool
	AntiCheatReason string
}

// UserStats — агрегаты пользователя для рейтинга.
type UserStats struct {
	UserID       string
	Username     string
	TotalAreaM2  float64
	DuelWins     int
	RunsLast7Day int
}

// Store — контракт слоя данных. Продуктовая реализация — PostgreSQL/PostGIS,
// в тестах и локальном запуске используется MemoryStore.
type Store interface {
	CreateRun(run Run) (Run, error)
	RunByClientID(userID, clientRunID string) (Run, error)
	Run(id string) (Run, error)
	AppendPoints(runID string, points []geo.Point) (int, error)
	UpdateRun(run Run) error
	TerritoriesInBBox(bbox BBox) ([]territory.Territory, error)
	SaveTerritory(t territory.Territory) error
	ReplaceOwner(territoryID, newOwnerID string, capturedAt, expiresAt time.Time) error
	ExtendTerritory(territoryID string, expiresAt time.Time) error
	Stats(userID string) (UserStats, error)
	SaveStats(stats UserStats) error
	Leaderboard(limit int) ([]UserStats, error)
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

// MemoryStore — потокобезопасное хранилище в памяти для локального запуска и
// тестов HTTP-слоя.
type MemoryStore struct {
	mu          sync.RWMutex
	runs        map[string]Run
	territories map[string]territory.Territory
	stats       map[string]UserStats
	seq         int
}

// NewMemoryStore создаёт пустое хранилище.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		runs:        map[string]Run{},
		territories: map[string]territory.Territory{},
		stats:       map[string]UserStats{},
	}
}

func (s *MemoryStore) nextID(prefix string) string {
	s.seq++
	return prefix + "-" + time.Now().UTC().Format("20060102150405") + "-" + strconv.Itoa(s.seq)
}

// CreateRun сохраняет новую пробежку и присваивает ей идентификатор.
func (s *MemoryStore) CreateRun(run Run) (Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run.ID = s.nextID("run")
	s.runs[run.ID] = run
	return run, nil
}

// RunByClientID ищет пробежку по клиентскому идентификатору (идемпотентность).
func (s *MemoryStore) RunByClientID(userID, clientRunID string) (Run, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.runs {
		if r.UserID == userID && r.ClientRunID == clientRunID {
			return r, nil
		}
	}
	return Run{}, ErrNotFound
}

// Run возвращает пробежку по идентификатору.
func (s *MemoryStore) Run(id string) (Run, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.runs[id]
	if !ok {
		return Run{}, ErrNotFound
	}
	return r, nil
}

// AppendPoints добавляет точки, игнорируя дубликаты по времени.
func (s *MemoryStore) AppendPoints(runID string, points []geo.Point) (int, error) {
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

// UpdateRun перезаписывает пробежку.
func (s *MemoryStore) UpdateRun(run Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.runs[run.ID]; !ok {
		return ErrNotFound
	}
	s.runs[run.ID] = run
	return nil
}

// TerritoriesInBBox возвращает территории, у которых хотя бы одна точка контура
// попадает в прямоугольник (продуктовая реализация — GIST-индекс PostGIS).
func (s *MemoryStore) TerritoriesInBBox(bbox BBox) ([]territory.Territory, error) {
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

// SaveTerritory сохраняет новую территорию.
func (s *MemoryStore) SaveTerritory(t territory.Territory) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.ID == "" {
		t.ID = s.nextID("terr")
	}
	s.territories[t.ID] = t
	return nil
}

// ReplaceOwner меняет владельца территории при перезахвате.
func (s *MemoryStore) ReplaceOwner(territoryID, newOwnerID string, capturedAt, expiresAt time.Time) error {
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
func (s *MemoryStore) ExtendTerritory(territoryID string, expiresAt time.Time) error {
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

// Stats возвращает агрегаты пользователя, создавая пустые при первом обращении.
func (s *MemoryStore) Stats(userID string) (UserStats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st, ok := s.stats[userID]
	if !ok {
		return UserStats{UserID: userID, Username: userID}, nil
	}
	return st, nil
}

// SaveStats сохраняет агрегаты пользователя.
func (s *MemoryStore) SaveStats(stats UserStats) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats[stats.UserID] = stats
	return nil
}

// Leaderboard возвращает топ пользователей по рейтингу.
func (s *MemoryStore) Leaderboard(limit int) ([]UserStats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]UserStats, 0, len(s.stats))
	for _, st := range s.stats {
		out = append(out, st)
	}
	sortByScoreDesc(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func sortByScoreDesc(items []UserStats) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && scoreOf(items[j]) > scoreOf(items[j-1]); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

func scoreOf(s UserStats) float64 {
	return territory.Score(territory.Stats{
		TotalAreaM2:  s.TotalAreaM2,
		DuelWins:     s.DuelWins,
		RunsLast7Day: s.RunsLast7Day,
	})
}
