// Package territory реализует игровую логику захвата территорий: превращение
// трека в полигоны, правила перезахвата, экспирацию и расчёт рангов.
package territory

import (
	"time"

	"github.com/Squik1337/RunGo/backend/internal/geo"
)

// HoldDuration — время удержания территории без активности владельца.
const HoldDuration = 7 * 24 * time.Hour

// RecaptureThresholdPct — доля периметра чужого полигона, которую нужно
// пробежать, чтобы забрать его себе.
const RecaptureThresholdPct = 50

// Territory — территория на карте.
type Territory struct {
	ID         string
	OwnerID    string
	Polygon    geo.Polygon
	AreaM2     float64
	CapturedAt time.Time
	ExpiresAt  time.Time
}

// Expired сообщает, освободилась ли территория к моменту now.
func (t Territory) Expired(now time.Time) bool {
	return !t.ExpiresAt.After(now)
}

// Rules — настраиваемые параметры расчёта захватов.
type Rules struct {
	Loop                  geo.LoopOptions
	ToleranceM            float64
	RecaptureThresholdPct float64
	HoldDuration          time.Duration
}

// DefaultRules — правила по умолчанию согласно спецификации.
func DefaultRules() Rules {
	return Rules{
		Loop:                  geo.DefaultLoopOptions(),
		ToleranceM:            geo.DefaultLoopOptions().ToleranceM,
		RecaptureThresholdPct: RecaptureThresholdPct,
		HoldDuration:          HoldDuration,
	}
}

// NewCapture — новая территория, созданная замкнутой петлёй.
type NewCapture struct {
	Polygon geo.Polygon
	AreaM2  float64
}

// Recapture — переход чужой территории к бегуну.
type Recapture struct {
	TerritoryID         string
	PreviousOwnerID     string
	AreaM2              float64
	PerimeterCoveredPct float64
}

// Result — итог обработки завершённой пробежки.
type Result struct {
	NewCaptures  []NewCapture
	Recaptures   []Recapture
	Refreshed    []string // ID своих территорий, у которых продлён срок
	TotalAreaM2  float64
	CapturesUsed int
}

// Processor превращает трек пробежки в изменения территорий. Не обращается к
// БД: репозиторий передаёт уже найденные пересекающиеся территории.
type Processor struct {
	rules Rules
}

// NewProcessor создаёт процессор с заданными правилами.
func NewProcessor(rules Rules) *Processor {
	if rules.ToleranceM <= 0 {
		rules = DefaultRules()
	}
	return &Processor{rules: rules}
}

// Process вычисляет результат пробежки runnerID по треку track с учётом уже
// существующих территорий nearby (обычно — выборка по bbox трека).
//
// Порядок правил:
//  1. Для каждой чужой территории, у которой покрыто >= порога периметра —
//     перезахват.
//  2. Свои непросроченные территории, задетые треком, продлеваются.
//  3. Замкнутые петли трека дают новые территории, если их центр не попал в
//     только что перезахваченную или продлённую территорию.
func (p *Processor) Process(runnerID string, track []geo.Point, nearby []Territory, now time.Time) Result {
	var res Result
	claimed := make(map[string]bool, len(nearby))

	for _, t := range nearby {
		if t.OwnerID == runnerID || t.Expired(now) {
			continue
		}
		pct := geo.PerimeterCoveredPct(t.Polygon, track, p.rules.ToleranceM)
		if pct < p.rules.RecaptureThresholdPct {
			continue
		}
		claimed[t.ID] = true
		res.Recaptures = append(res.Recaptures, Recapture{
			TerritoryID:         t.ID,
			PreviousOwnerID:     t.OwnerID,
			AreaM2:              t.AreaM2,
			PerimeterCoveredPct: pct,
		})
		res.TotalAreaM2 += t.AreaM2
	}

	for _, t := range nearby {
		if t.OwnerID != runnerID || claimed[t.ID] {
			continue
		}
		if trackTouches(t, track, p.rules.ToleranceM) {
			claimed[t.ID] = true
			res.Refreshed = append(res.Refreshed, t.ID)
		}
	}

	for _, loop := range geo.FindLoops(track, p.rules.Loop) {
		if coveredByClaimed(loop.Polygon, nearby, claimed) {
			continue
		}
		res.NewCaptures = append(res.NewCaptures, NewCapture{
			Polygon: loop.Polygon,
			AreaM2:  loop.AreaM2,
		})
		res.TotalAreaM2 += loop.AreaM2
	}

	res.CapturesUsed = len(res.NewCaptures) + len(res.Recaptures)
	return res
}

// ExpiresAt возвращает момент, до которого территория удерживается.
func (p *Processor) ExpiresAt(capturedAt time.Time) time.Time {
	return capturedAt.Add(p.rules.HoldDuration)
}

func trackTouches(t Territory, track []geo.Point, toleranceM float64) bool {
	for _, pt := range track {
		if geo.Contains(t.Polygon, pt) {
			return true
		}
	}
	return geo.PerimeterCoveredPct(t.Polygon, track, toleranceM) > 0
}

func coveredByClaimed(poly geo.Polygon, nearby []Territory, claimed map[string]bool) bool {
	center := centroid(poly)
	for _, t := range nearby {
		if claimed[t.ID] && geo.Contains(t.Polygon, center) {
			return true
		}
	}
	return false
}

func centroid(poly geo.Polygon) geo.Point {
	var lat, lon float64
	for _, p := range poly.Ring {
		lat += p.Lat
		lon += p.Lon
	}
	n := float64(len(poly.Ring))
	if n == 0 {
		return geo.Point{}
	}
	return geo.Point{Lat: lat / n, Lon: lon / n}
}
