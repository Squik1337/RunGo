package geo

import (
	"math"
	"math/rand"
	"testing"
)

func TestDistanceKnownPair(t *testing.T) {
	// Москва (Красная площадь) — Санкт-Петербург (Дворцовая), ~634 км.
	a := Point{Lat: 55.7539, Lon: 37.6208}
	b := Point{Lat: 59.9398, Lon: 30.3146}
	got := Distance(a, b)
	if math.Abs(got-634_000) > 5_000 {
		t.Fatalf("distance = %.0f м, ожидалось ~634000 м", got)
	}
}

func TestDistanceShortLeg(t *testing.T) {
	a := Point{Lat: 55.75, Lon: 37.62}
	b := Point{Lat: 55.75, Lon: 37.621}
	got := Distance(a, b)
	if math.Abs(got-62.6) > 1 {
		t.Fatalf("distance = %.2f м, ожидалось ~62.6 м", got)
	}
}

func TestTrackDistanceAndElevation(t *testing.T) {
	pts := []Point{
		{Lat: 55.75, Lon: 37.62, AltitudeM: 100},
		{Lat: 55.751, Lon: 37.62, AltitudeM: 100.5},
		{Lat: 55.752, Lon: 37.62, AltitudeM: 105},
		{Lat: 55.753, Lon: 37.62, AltitudeM: 101},
	}
	if d := TrackDistance(pts); math.Abs(d-333) > 3 {
		t.Fatalf("track distance = %.1f, ожидалось ~333", d)
	}
	// Приращение 0.5 м считается шумом и отбрасывается, 4.5 м — учитывается.
	if g := ElevationGain(pts, 1); math.Abs(g-4.5) > 0.01 {
		t.Fatalf("elevation gain = %.2f, ожидалось 4.5", g)
	}
	if TrackDistance(nil) != 0 {
		t.Fatal("пустой трек должен давать нулевую дистанцию")
	}
}

func TestPlaneRoundTrip(t *testing.T) {
	origin := Point{Lat: 55.75, Lon: 37.62}
	plane := NewPlane(origin)
	pt := Point{Lat: 55.7523, Lon: 37.6241}

	back := plane.Unproject(plane.Project(pt))
	if Distance(pt, back) > 0.01 {
		t.Fatalf("проекция не обратима: %v -> %v", pt, back)
	}
	if v := plane.Project(origin); v.X != 0 || v.Y != 0 {
		t.Fatalf("начало проекции должно быть в нуле, получено %v", v)
	}
}

func TestFilterAccuracy(t *testing.T) {
	pts := []Point{
		{Lat: 1, AccuracyM: 5},
		{Lat: 2, AccuracyM: 80},
		{Lat: 3},
		{Lat: 4, AccuracyM: 50},
	}
	got := FilterAccuracy(pts, 50)
	if len(got) != 3 {
		t.Fatalf("ожидалось 3 точки, получено %d", len(got))
	}
	for _, p := range got {
		if p.Lat == 2 {
			t.Fatal("точка с погрешностью 80 м должна быть отброшена")
		}
	}
}

func TestKalmanReducesNoise(t *testing.T) {
	rnd := rand.New(rand.NewSource(42))
	var truth, noisy []Point
	for i := 0; i < 120; i++ {
		lat := 55.75 + float64(i)*0.00002 // ~2.2 м/с
		truth = append(truth, Point{Lat: lat, Lon: 37.62, TimeS: float64(i)})
		noisy = append(noisy, Point{
			Lat:       lat + rnd.NormFloat64()*0.00012, // ~±13 м
			Lon:       37.62 + rnd.NormFloat64()*0.0002,
			TimeS:     float64(i),
			AccuracyM: 15,
		})
	}

	smoothed := Kalman(noisy, DefaultKalman())
	if len(smoothed) != len(noisy) {
		t.Fatalf("фильтр изменил число точек: %d != %d", len(smoothed), len(noisy))
	}

	before, after := 0.0, 0.0
	for i := range truth {
		before += Distance(truth[i], noisy[i])
		after += Distance(truth[i], smoothed[i])
	}
	if after >= before {
		t.Fatalf("ошибка не уменьшилась: было %.1f м, стало %.1f м", before, after)
	}
	if Distance(truth[0], smoothed[0]) >= Distance(truth[0], noisy[0]) {
		t.Fatal("двусторонний проход должен уточнять и первую точку")
	}
}

func TestKalmanShortTrack(t *testing.T) {
	if got := Kalman(nil, KalmanOptions{}); len(got) != 0 {
		t.Fatal("пустой трек должен остаться пустым")
	}
	one := []Point{{Lat: 1, Lon: 2}}
	if got := Kalman(one, KalmanOptions{}); len(got) != 1 || got[0] != one[0] {
		t.Fatal("трек из одной точки не должен меняться")
	}
}

func TestSimplifyKeepsShape(t *testing.T) {
	var pts []Point
	for i := 0; i <= 100; i++ {
		pts = append(pts, Point{Lat: 55.75 + float64(i)*0.00002, Lon: 37.62, TimeS: float64(i)})
	}
	// Прямая линия сжимается до двух точек.
	got := Simplify(pts, 3)
	if len(got) != 2 {
		t.Fatalf("прямая должна упроститься до 2 точек, получено %d", len(got))
	}

	// Излом сохраняется.
	pts = append(pts, Point{Lat: 55.752, Lon: 37.625, TimeS: 101})
	got = Simplify(pts, 3)
	if len(got) < 3 {
		t.Fatalf("излом должен сохраниться, получено %d точек", len(got))
	}
	if got[0] != pts[0] || got[len(got)-1] != pts[len(pts)-1] {
		t.Fatal("первая и последняя точки должны сохраняться")
	}
	if len(Simplify(pts[:2], 3)) != 2 {
		t.Fatal("трек короче 3 точек возвращается как есть")
	}
}

func TestSegmentIntersection(t *testing.T) {
	p, ok := segmentIntersection(XY{0, 0}, XY{10, 10}, XY{0, 10}, XY{10, 0})
	if !ok || math.Abs(p.X-5) > 1e-9 || math.Abs(p.Y-5) > 1e-9 {
		t.Fatalf("ожидалось пересечение в (5,5), получено %v ok=%v", p, ok)
	}
	if _, ok := segmentIntersection(XY{0, 0}, XY{1, 0}, XY{0, 1}, XY{1, 1}); ok {
		t.Fatal("параллельные отрезки не пересекаются")
	}
	if _, ok := segmentIntersection(XY{0, 0}, XY{1, 1}, XY{5, 5}, XY{6, 6}); ok {
		t.Fatal("коллинеарные разнесённые отрезки не пересекаются")
	}
	if _, ok := segmentIntersection(XY{0, 0}, XY{1, 1}, XY{2, 0}, XY{2, 5}); ok {
		t.Fatal("отрезки за пределами друг друга не пересекаются")
	}
}

func TestPointSegmentDistanceDegenerate(t *testing.T) {
	if d := pointSegmentDistance(XY{3, 4}, XY{0, 0}, XY{0, 0}); math.Abs(d-5) > 1e-9 {
		t.Fatalf("distance = %.3f, ожидалось 5", d)
	}
}
