package territory

import (
	"math"
	"testing"
	"time"

	"github.com/Squik1337/RunGo/backend/internal/geo"
)

var now = time.Date(2026, 7, 26, 10, 0, 0, 0, time.UTC)

// squareTrack строит замкнутый маршрут-квадрат вокруг center со стороной sideM.
func squareTrack(center geo.Point, sideM float64, pointsPerSide int) []geo.Point {
	plane := geo.NewPlane(center)
	half := sideM / 2
	corners := []geo.XY{
		{X: -half, Y: -half}, {X: half, Y: -half}, {X: half, Y: half},
		{X: -half, Y: half}, {X: -half, Y: -half},
	}
	stepS := sideM / float64(pointsPerSide) / 3
	var pts []geo.Point
	timeS := 0.0
	for i := 1; i < len(corners); i++ {
		a, b := corners[i-1], corners[i]
		for s := 0; s < pointsPerSide; s++ {
			t := float64(s) / float64(pointsPerSide)
			p := plane.Unproject(geo.XY{X: a.X + t*(b.X-a.X), Y: a.Y + t*(b.Y-a.Y)})
			p.TimeS = timeS
			timeS += stepS
			pts = append(pts, p)
		}
	}
	closing := plane.Unproject(corners[0])
	closing.TimeS = timeS
	return append(pts, closing)
}

func squarePolygon(center geo.Point, sideM float64) geo.Polygon {
	track := squareTrack(center, sideM, 1)
	return geo.Polygon{Ring: track[:len(track)-1]}
}

func TestProcessNewCapture(t *testing.T) {
	center := geo.Point{Lat: 55.75, Lon: 37.62}
	track := squareTrack(center, 200, 8)

	res := NewProcessor(DefaultRules()).Process("runner", track, nil, now)
	if len(res.NewCaptures) != 1 {
		t.Fatalf("ожидался 1 захват, получено %d", len(res.NewCaptures))
	}
	if math.Abs(res.NewCaptures[0].AreaM2-40_000) > 3_000 {
		t.Fatalf("площадь = %.0f м², ожидалось ~40000 м²", res.NewCaptures[0].AreaM2)
	}
	if res.CapturesUsed != 1 {
		t.Fatalf("CapturesUsed = %d, ожидалось 1", res.CapturesUsed)
	}
	if res.TotalAreaM2 != res.NewCaptures[0].AreaM2 {
		t.Fatal("суммарная площадь должна равняться площади единственного захвата")
	}
}

func TestProcessRecaptureOnFullPerimeter(t *testing.T) {
	center := geo.Point{Lat: 55.75, Lon: 37.62}
	track := squareTrack(center, 200, 8)
	enemy := Territory{
		ID:         "t1",
		OwnerID:    "enemy",
		Polygon:    squarePolygon(center, 200),
		AreaM2:     40_000,
		CapturedAt: now.Add(-24 * time.Hour),
		ExpiresAt:  now.Add(6 * 24 * time.Hour),
	}

	res := NewProcessor(DefaultRules()).Process("runner", track, []Territory{enemy}, now)
	if len(res.Recaptures) != 1 {
		t.Fatalf("ожидался 1 перезахват, получено %d", len(res.Recaptures))
	}
	if res.Recaptures[0].PreviousOwnerID != "enemy" || res.Recaptures[0].TerritoryID != "t1" {
		t.Fatalf("неверные данные перезахвата: %+v", res.Recaptures[0])
	}
	if res.Recaptures[0].PerimeterCoveredPct < 90 {
		t.Fatalf("покрытие периметра = %.1f%%, ожидалось ~100%%", res.Recaptures[0].PerimeterCoveredPct)
	}
	// Петля попала внутрь перезахваченной территории — новых захватов нет.
	if len(res.NewCaptures) != 0 {
		t.Fatalf("новых захватов быть не должно, получено %d", len(res.NewCaptures))
	}
}

func TestProcessNoRecaptureBelowThreshold(t *testing.T) {
	center := geo.Point{Lat: 55.75, Lon: 37.62}
	full := squareTrack(center, 200, 8)
	quarter := full[:len(full)/4] // ~25% периметра
	enemy := Territory{
		ID:        "t1",
		OwnerID:   "enemy",
		Polygon:   squarePolygon(center, 200),
		AreaM2:    40_000,
		ExpiresAt: now.Add(time.Hour),
	}

	res := NewProcessor(DefaultRules()).Process("runner", quarter, []Territory{enemy}, now)
	if len(res.Recaptures) != 0 {
		t.Fatalf("перезахвата быть не должно, получено %d", len(res.Recaptures))
	}
	if res.CapturesUsed != 0 {
		t.Fatalf("CapturesUsed = %d, ожидалось 0", res.CapturesUsed)
	}
}

func TestProcessExpiredEnemyTerritoryIsNotRecaptured(t *testing.T) {
	center := geo.Point{Lat: 55.75, Lon: 37.62}
	track := squareTrack(center, 200, 8)
	stale := Territory{
		ID:        "t1",
		OwnerID:   "enemy",
		Polygon:   squarePolygon(center, 200),
		AreaM2:    40_000,
		ExpiresAt: now.Add(-time.Minute), // срок удержания истёк
	}

	res := NewProcessor(DefaultRules()).Process("runner", track, []Territory{stale}, now)
	if len(res.Recaptures) != 0 {
		t.Fatal("просроченная территория свободна, перезахват не нужен")
	}
	if len(res.NewCaptures) != 1 {
		t.Fatalf("свободная зона должна захватываться заново, получено %d", len(res.NewCaptures))
	}
}

func TestProcessRefreshesOwnTerritory(t *testing.T) {
	center := geo.Point{Lat: 55.75, Lon: 37.62}
	track := squareTrack(center, 200, 8)
	own := Territory{
		ID:        "mine",
		OwnerID:   "runner",
		Polygon:   squarePolygon(center, 200),
		AreaM2:    40_000,
		ExpiresAt: now.Add(time.Hour),
	}

	res := NewProcessor(DefaultRules()).Process("runner", track, []Territory{own}, now)
	if len(res.Refreshed) != 1 || res.Refreshed[0] != "mine" {
		t.Fatalf("своя территория должна продлеваться, получено %v", res.Refreshed)
	}
	if len(res.NewCaptures) != 0 {
		t.Fatalf("повторный захват своей территории не нужен, получено %d", len(res.NewCaptures))
	}
	if res.TotalAreaM2 != 0 {
		t.Fatalf("продление не добавляет площадь, получено %.0f", res.TotalAreaM2)
	}
}

func TestExpiresAtAndExpired(t *testing.T) {
	p := NewProcessor(DefaultRules())
	if got := p.ExpiresAt(now); !got.Equal(now.Add(HoldDuration)) {
		t.Fatalf("ExpiresAt = %v, ожидалось +7 дней", got)
	}
	if !(Territory{ExpiresAt: now}).Expired(now) {
		t.Fatal("территория с истекающим сроком считается просроченной")
	}
	if (Territory{ExpiresAt: now.Add(time.Second)}).Expired(now) {
		t.Fatal("территория с запасом времени не просрочена")
	}
}

func TestNewProcessorFallsBackToDefaults(t *testing.T) {
	p := NewProcessor(Rules{})
	if p.rules.RecaptureThresholdPct != RecaptureThresholdPct {
		t.Fatalf("порог перезахвата = %.1f, ожидалось %d", p.rules.RecaptureThresholdPct, RecaptureThresholdPct)
	}
	if p.rules.HoldDuration != HoldDuration {
		t.Fatal("срок удержания должен быть равен значению по умолчанию")
	}
}

func TestScoreAndRank(t *testing.T) {
	// 4000 м² * 0.5 + 3 победы * 10 + min(10,7)*5 = 2000 + 30 + 35.
	got := Score(Stats{TotalAreaM2: 4000, DuelWins: 3, RunsLast7Day: 10})
	if math.Abs(got-2065) > 0.001 {
		t.Fatalf("Score = %.2f, ожидалось 2065", got)
	}
	if s := Score(Stats{RunsLast7Day: -5}); s != 0 {
		t.Fatalf("отрицательная активность не должна давать бонус, получено %.2f", s)
	}

	r := RankFor(got)
	if r.Level != 2 || r.Name != "silver" {
		t.Fatalf("ранг = %d/%s, ожидалось 2/silver", r.Level, r.Name)
	}
	if math.Abs(r.ProgressPct-6.5) > 0.001 {
		t.Fatalf("прогресс = %.2f%%, ожидалось 6.5%%", r.ProgressPct)
	}
	if RankFor(-100).Level != 0 {
		t.Fatal("отрицательный счёт даёт нулевой ранг")
	}
	top := RankFor(999_999)
	if top.Level != len(RankNames)-1 || top.Name != "immortal" || top.ProgressPct != 100 {
		t.Fatalf("максимальный ранг рассчитан неверно: %+v", top)
	}
}
