package geo

import (
	"math"
	"math/rand"
	"testing"
)

// square строит квадратную петлю со стороной sideM, замкнутую в исходной точке.
func square(center Point, sideM float64, pointsPerSide int, noiseM float64, rnd *rand.Rand) []Point {
	plane := NewPlane(center)
	half := sideM / 2
	corners := []XY{
		{-half, -half}, {half, -half}, {half, half}, {-half, half}, {-half, -half},
	}
	var pts []Point
	timeS := 0.0
	// Бегун движется со скоростью 3 м/с: шаг по времени зависит от длины шага.
	stepS := sideM / float64(pointsPerSide) / 3
	for i := 1; i < len(corners); i++ {
		a, b := corners[i-1], corners[i]
		for s := 0; s < pointsPerSide; s++ {
			t := float64(s) / float64(pointsPerSide)
			v := XY{X: a.X + t*(b.X-a.X), Y: a.Y + t*(b.Y-a.Y)}
			if noiseM > 0 && rnd != nil {
				v.X += rnd.NormFloat64() * noiseM
				v.Y += rnd.NormFloat64() * noiseM
			}
			p := plane.Unproject(v)
			p.TimeS = timeS
			timeS += stepS
			pts = append(pts, p)
		}
	}
	closing := plane.Unproject(corners[0])
	closing.TimeS = timeS
	return append(pts, closing)
}

func TestPolygonAreaSquare(t *testing.T) {
	ring := square(Point{Lat: 55.75, Lon: 37.62}, 200, 1, 0, nil)
	area := PolygonArea(Polygon{Ring: ring[:len(ring)-1]})
	if math.Abs(area-40_000) > 40 { // допуск 0.1%
		t.Fatalf("площадь = %.1f м², ожидалось 40000 м²", area)
	}
	if PolygonArea(Polygon{Ring: ring[:2]}) != 0 {
		t.Fatal("вырожденный контур должен иметь нулевую площадь")
	}
}

func TestPolygonAreaInvariants(t *testing.T) {
	ring := square(Point{Lat: 55.75, Lon: 37.62}, 300, 1, 0, nil)
	ring = ring[:len(ring)-1]
	base := PolygonArea(Polygon{Ring: ring})

	tolerance := base * 0.001 // 0.1%: разные начала локальной проекции

	reversed := make([]Point, len(ring))
	for i := range ring {
		reversed[len(ring)-1-i] = ring[i]
	}
	if math.Abs(PolygonArea(Polygon{Ring: reversed})-base) > tolerance {
		t.Fatal("площадь должна не зависеть от направления обхода")
	}

	rotated := append(append([]Point{}, ring[2:]...), ring[:2]...)
	if math.Abs(PolygonArea(Polygon{Ring: rotated})-base) > tolerance {
		t.Fatal("площадь должна не зависеть от начальной точки контура")
	}
}

func TestPerimeterAndContains(t *testing.T) {
	center := Point{Lat: 55.75, Lon: 37.62}
	ring := square(center, 200, 1, 0, nil)
	poly := Polygon{Ring: ring[:len(ring)-1]}

	if p := Perimeter(poly); math.Abs(p-800) > 2 {
		t.Fatalf("периметр = %.1f м, ожидалось 800 м", p)
	}
	if !Contains(poly, center) {
		t.Fatal("центр должен лежать внутри полигона")
	}
	outside := NewPlane(center).Unproject(XY{X: 500, Y: 0})
	if Contains(poly, outside) {
		t.Fatal("точка в 500 м не должна лежать внутри")
	}
	if Contains(Polygon{Ring: ring[:2]}, center) {
		t.Fatal("вырожденный полигон не содержит точек")
	}
	if Perimeter(Polygon{}) != 0 {
		t.Fatal("пустой полигон имеет нулевой периметр")
	}
}

func TestFindLoopsPerfectSquare(t *testing.T) {
	pts := square(Point{Lat: 55.75, Lon: 37.62}, 200, 4, 0, nil)
	loops := FindLoops(pts, DefaultLoopOptions())
	if len(loops) != 1 {
		t.Fatalf("ожидалась одна петля, найдено %d", len(loops))
	}
	if math.Abs(loops[0].AreaM2-40_000) > 2_000 {
		t.Fatalf("площадь петли = %.0f м², ожидалось ~40000 м²", loops[0].AreaM2)
	}
}

// circle строит круговой маршрут радиуса radiusM с записью 1 Гц при темпе 3 м/с.
// turns задаёт число оборотов: 1.05 имитирует реального бегуна, который слегка
// перебегает точку старта, из-за чего трек пересекает сам себя.
func circle(center Point, radiusM float64, points int, turns, noiseM float64, rnd *rand.Rand) []Point {
	plane := NewPlane(center)
	stepS := 2 * math.Pi * radiusM / float64(points) / 3
	total := int(float64(points) * turns)
	pts := make([]Point, 0, total+1)
	for i := 0; i <= total; i++ {
		a := 2 * math.Pi * float64(i) / float64(points)
		v := XY{X: radiusM * math.Cos(a), Y: radiusM * math.Sin(a)}
		if noiseM > 0 && rnd != nil {
			v.X += rnd.NormFloat64() * noiseM
			v.Y += rnd.NormFloat64() * noiseM
		}
		p := plane.Unproject(v)
		p.TimeS = float64(i) * stepS
		p.AccuracyM = 15
		pts = append(pts, p)
	}
	return pts
}

func TestFindLoopsWithGPSNoise(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	noisy := circle(Point{Lat: 55.75, Lon: 37.62}, 120, 250, 1.05, 12, rnd)
	track := Simplify(Kalman(noisy, DefaultKalman()), 3)

	loops := FindLoops(track, DefaultLoopOptions())
	if len(loops) == 0 {
		t.Fatal("шумная петля должна распознаваться после сглаживания")
	}
	// Эталон: πr² ≈ 45239 м²; сглаживание слегка «стягивает» контур.
	if loops[0].AreaM2 < 35_000 || loops[0].AreaM2 > 55_000 {
		t.Fatalf("площадь = %.0f м², ожидалось ~45000 м²", loops[0].AreaM2)
	}
}

func TestFindLoopsFigureEight(t *testing.T) {
	// «Восьмёрка»: две петли по 200x200 м, соединённые в общей точке.
	first := square(Point{Lat: 55.75, Lon: 37.62}, 200, 4, 0, nil)
	second := square(Point{Lat: 55.7536, Lon: 37.62}, 200, 4, 0, nil)
	pts := append(first, second...)

	loops := FindLoops(pts, DefaultLoopOptions())
	if len(loops) != 2 {
		t.Fatalf("ожидалось 2 петли, найдено %d", len(loops))
	}
	for i, l := range loops {
		if math.Abs(l.AreaM2-40_000) > 5_000 {
			t.Fatalf("петля %d: площадь %.0f м², ожидалось ~40000 м²", i, l.AreaM2)
		}
	}
}

func TestFindLoopsOpenRoute(t *testing.T) {
	var pts []Point
	for i := 0; i < 50; i++ {
		pts = append(pts, Point{Lat: 55.75 + float64(i)*0.0002, Lon: 37.62, TimeS: float64(i * 2)})
	}
	if loops := FindLoops(pts, DefaultLoopOptions()); len(loops) != 0 {
		t.Fatalf("незамкнутый маршрут не должен давать петель, найдено %d", len(loops))
	}
	if loops := FindLoops(pts[:3], DefaultLoopOptions()); loops != nil {
		t.Fatal("трек короче 4 точек не анализируется")
	}
}

func TestFindLoopsRejectsTinyLoop(t *testing.T) {
	// Петля 5x5 м = 25 м² — меньше минимальных 100 м².
	pts := square(Point{Lat: 55.75, Lon: 37.62}, 5, 3, 0, nil)
	if loops := FindLoops(pts, DefaultLoopOptions()); len(loops) != 0 {
		t.Fatalf("петля меньше минимальной площади не должна засчитываться, найдено %d", len(loops))
	}
}

func TestPerimeterCoveredPct(t *testing.T) {
	center := Point{Lat: 55.75, Lon: 37.62}
	ring := square(center, 200, 4, 0, nil)
	poly := Polygon{Ring: ring[:len(ring)-1]}

	if pct := PerimeterCoveredPct(poly, ring, 5); pct < 99 {
		t.Fatalf("полный обход должен давать ~100%%, получено %.1f%%", pct)
	}

	half := ring[:len(ring)/2]
	pct := PerimeterCoveredPct(poly, half, 5)
	if pct < 40 || pct > 60 {
		t.Fatalf("половина обхода должна давать ~50%%, получено %.1f%%", pct)
	}

	far := []Point{{Lat: 56.0, Lon: 38.0}, {Lat: 56.001, Lon: 38.001}}
	if pct := PerimeterCoveredPct(poly, far, 5); pct != 0 {
		t.Fatalf("удалённый трек не покрывает периметр, получено %.1f%%", pct)
	}
	if pct := PerimeterCoveredPct(poly, nil, 5); pct != 0 {
		t.Fatal("пустой трек не покрывает периметр")
	}
	if pct := PerimeterCoveredPct(poly, ring, 0); pct != 0 {
		t.Fatal("нулевой допуск должен давать 0")
	}
	if pct := PerimeterCoveredPct(poly, []Point{center}, 200); pct == 0 {
		t.Fatal("одиночная точка в пределах допуска должна учитываться")
	}
}
