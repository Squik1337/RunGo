package tracking

import (
	"math"
	"strings"
	"testing"

	"github.com/Squik1337/RunGo/backend/internal/geo"
)

// straight строит прямой трек длиной points шагов по stepM метров и скоростью speedMPS.
func straight(points int, stepM, speedMPS float64, hr, cadence int) []geo.Point {
	center := geo.Point{Lat: 55.75, Lon: 37.62}
	plane := geo.NewPlane(center)
	pts := make([]geo.Point, 0, points)
	for i := 0; i < points; i++ {
		p := plane.Unproject(geo.XY{X: 0, Y: float64(i) * stepM})
		p.TimeS = float64(i) * stepM / speedMPS
		p.HeartRate = hr
		p.Cadence = cadence
		p.AltitudeM = 100
		pts = append(pts, p)
	}
	return pts
}

func TestComputeMetrics(t *testing.T) {
	// 3000 м со скоростью 3 м/с: 1000 с, темп 333.3 с/км, 3 сплита.
	pts := straight(301, 10, 3, 150, 170)
	m := Compute(pts)

	if math.Abs(m.DistanceM-3000) > 5 {
		t.Fatalf("дистанция = %.1f м, ожидалось 3000 м", m.DistanceM)
	}
	if math.Abs(m.DurationS-1000) > 1 {
		t.Fatalf("длительность = %.1f с, ожидалось 1000 с", m.DurationS)
	}
	if math.Abs(m.AvgPaceSPerKM-333.3) > 1 {
		t.Fatalf("темп = %.1f с/км, ожидалось 333.3", m.AvgPaceSPerKM)
	}
	if math.Abs(m.MaxSpeedMPS-3) > 0.05 {
		t.Fatalf("максимальная скорость = %.2f м/с, ожидалось 3", m.MaxSpeedMPS)
	}
	if m.AvgHeartRate != 150 || m.AvgCadence != 170 {
		t.Fatalf("пульс/каденс = %d/%d, ожидалось 150/170", m.AvgHeartRate, m.AvgCadence)
	}
	if len(m.Splits) != 3 {
		t.Fatalf("сплитов = %d, ожидалось 3", len(m.Splits))
	}
	for i, s := range m.Splits {
		if s.KM != i+1 {
			t.Fatalf("сплит %d имеет номер %d", i, s.KM)
		}
		if math.Abs(s.DurationS-333.3) > 4 {
			t.Fatalf("сплит %d: %.1f с, ожидалось ~333 с", s.KM, s.DurationS)
		}
		if s.AvgHeartRate != 150 {
			t.Fatalf("сплит %d: пульс %d, ожидалось 150", s.KM, s.AvgHeartRate)
		}
	}
}

func TestComputeEmptyAndSensorlessTrack(t *testing.T) {
	if m := Compute(nil); m.DistanceM != 0 || len(m.Splits) != 0 {
		t.Fatal("пустой трек не даёт метрик")
	}
	pts := straight(50, 10, 3, 0, 0)
	m := Compute(pts)
	if m.AvgHeartRate != 0 || m.AvgCadence != 0 {
		t.Fatal("без датчиков средние значения должны остаться нулевыми")
	}
	if len(m.Splits) != 0 {
		t.Fatalf("на 490 м сплитов быть не должно, получено %d", len(m.Splits))
	}
}

func TestPreprocessDropsInaccurateAndSmooths(t *testing.T) {
	pts := straight(60, 5, 3, 140, 165)
	pts[10].AccuracyM = 120 // выброс, должен быть отфильтрован
	pts[10].Lat += 0.002    // ~220 м в сторону

	out := Preprocess(pts, 3)
	if len(out) >= len(pts) {
		t.Fatalf("трек должен упроститься: %d -> %d", len(pts), len(out))
	}
	for _, p := range out {
		if p.AccuracyM > 50 {
			t.Fatal("точка с плохой точностью попала в результат")
		}
	}
	if d := geo.TrackDistance(out); math.Abs(d-295) > 30 {
		t.Fatalf("длина упрощённого трека = %.1f м, ожидалось ~295 м", d)
	}
}

func TestCheckCleanRun(t *testing.T) {
	pts := straight(100, 3, 3, 150, 170)
	rep := Check(pts, Context{SensorAvailable: true, SensorCadenceSeen: true}, DefaultLimits())

	if rep.Verdict != VerdictClean {
		t.Fatalf("вердикт = %s (%s), ожидался clean", rep.Verdict, rep.Reason)
	}
	if len(rep.AcceptedPoints) != len(pts) || rep.DroppedPoints != 0 {
		t.Fatalf("все точки должны быть приняты: принято %d, отброшено %d",
			len(rep.AcceptedPoints), rep.DroppedPoints)
	}
}

func TestCheckDropsOverspeedPoints(t *testing.T) {
	pts := straight(20, 3, 3, 150, 170)
	pts[10].Lat += 0.0005 // ~55 м за 1 с = 200 км/ч, но меньше порога телепортации

	rep := Check(pts, Context{}, DefaultLimits())
	if rep.Verdict != VerdictClean {
		t.Fatalf("вердикт = %s, ожидался clean с отброшенной точкой", rep.Verdict)
	}
	if rep.DroppedPoints != 1 {
		t.Fatalf("отброшено %d точек, ожидалась 1", rep.DroppedPoints)
	}
	if len(rep.AcceptedPoints) != len(pts)-1 {
		t.Fatalf("принято %d точек, ожидалось %d", len(rep.AcceptedPoints), len(pts)-1)
	}
}

func TestCheckTeleportIsSuspicious(t *testing.T) {
	pts := straight(20, 3, 3, 150, 170)
	pts[5].Lat += 0.002 // ~220 м за 1 с

	rep := Check(pts, Context{}, DefaultLimits())
	if rep.Verdict != VerdictSuspicious {
		t.Fatalf("вердикт = %s, ожидался suspicious", rep.Verdict)
	}
	if !strings.HasPrefix(rep.Reason, "teleport_") {
		t.Fatalf("причина = %q, ожидался префикс teleport_", rep.Reason)
	}
}

func TestCheckMockLocationIsInvalid(t *testing.T) {
	rep := Check(straight(10, 3, 3, 0, 0), Context{MockLocation: true}, DefaultLimits())
	if rep.Verdict != VerdictInvalid || rep.Reason != "mock_location" {
		t.Fatalf("ожидался invalid/mock_location, получено %s/%s", rep.Verdict, rep.Reason)
	}
}

func TestCheckNotEnoughPoints(t *testing.T) {
	rep := Check(straight(1, 3, 3, 0, 0), Context{}, AntiCheatLimits{})
	if rep.Verdict != VerdictInvalid || rep.Reason != "not_enough_points" {
		t.Fatalf("ожидался invalid/not_enough_points, получено %s/%s", rep.Verdict, rep.Reason)
	}
}

func TestCheckAllPointsRejected(t *testing.T) {
	// Два дубля по времени: обе точки после первой отбрасываются.
	pts := straight(3, 3, 3, 0, 0)
	pts[1].TimeS = pts[0].TimeS
	pts[2].TimeS = pts[0].TimeS

	rep := Check(pts, Context{}, DefaultLimits())
	if rep.Verdict != VerdictInvalid || rep.Reason != "all_points_rejected" {
		t.Fatalf("ожидался invalid/all_points_rejected, получено %s/%s", rep.Verdict, rep.Reason)
	}
	if rep.DroppedPoints != 2 {
		t.Fatalf("отброшено %d точек, ожидалось 2", rep.DroppedPoints)
	}
}

func TestCheckNoCadenceWhileMoving(t *testing.T) {
	pts := straight(300, 3, 3, 150, 0) // ~900 м без каденса
	rep := Check(pts, Context{SensorAvailable: true}, DefaultLimits())

	if rep.Verdict != VerdictSuspicious || rep.Reason != "no_cadence_while_moving" {
		t.Fatalf("ожидался suspicious/no_cadence_while_moving, получено %s/%s", rep.Verdict, rep.Reason)
	}
}
