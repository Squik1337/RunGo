package tracking

import (
	"fmt"

	"github.com/Squik1337/RunGo/backend/internal/geo"
)

// Verdict — вердикт античита по пробежке.
type Verdict string

const (
	// VerdictClean — пробежка засчитывается полностью.
	VerdictClean Verdict = "clean"
	// VerdictSuspicious — территории не начисляются до проверки.
	VerdictSuspicious Verdict = "suspicious"
	// VerdictInvalid — пробежка не учитывается в статистике.
	VerdictInvalid Verdict = "invalid"
)

// AntiCheatLimits — пороги проверок аномалий.
type AntiCheatLimits struct {
	MaxSpeedMPS      float64 // мгновенная скорость (40 км/ч = 11.11 м/с)
	TeleportM        float64 // скачок за одну секунду
	MinPointsForRun  int
	MockLocationFail bool // помечать mock location как invalid
}

// DefaultLimits — пороги по спецификации.
func DefaultLimits() AntiCheatLimits {
	return AntiCheatLimits{
		MaxSpeedMPS:      40_000.0 / 3600.0,
		TeleportM:        100,
		MinPointsForRun:  2,
		MockLocationFail: true,
	}
}

// Report — результат античит-проверки.
type Report struct {
	Verdict        Verdict
	Reason         string
	DroppedPoints  int
	AcceptedPoints []geo.Point
	MaxObservedMPS float64
}

// Context — внешние признаки, сообщаемые клиентом.
type Context struct {
	MockLocation bool
	// SensorCadenceSeen — были ли ненулевые значения каденса/шагомера.
	SensorCadenceSeen bool
	// SensorAvailable — устройство сообщает о наличии акселерометра.
	SensorAvailable bool
}

// Check валидирует трек: отбрасывает точки со сверхскоростью, помечает
// телепортацию и подозрительные признаки датчиков.
func Check(points []geo.Point, ctx Context, limits AntiCheatLimits) Report {
	if limits.MaxSpeedMPS <= 0 {
		limits = DefaultLimits()
	}
	report := Report{Verdict: VerdictClean, AcceptedPoints: make([]geo.Point, 0, len(points))}

	if ctx.MockLocation && limits.MockLocationFail {
		return Report{Verdict: VerdictInvalid, Reason: "mock_location"}
	}
	if len(points) < limits.MinPointsForRun {
		return Report{Verdict: VerdictInvalid, Reason: "not_enough_points"}
	}

	report.AcceptedPoints = append(report.AcceptedPoints, points[0])
	last := points[0]
	for _, cur := range points[1:] {
		d := geo.Distance(last, cur)
		dt := cur.TimeS - last.TimeS
		if dt <= 0 {
			report.DroppedPoints++
			continue
		}
		v := d / dt
		if v > report.MaxObservedMPS {
			report.MaxObservedMPS = v
		}
		if d > limits.TeleportM && dt <= 1 {
			return Report{
				Verdict:        VerdictSuspicious,
				Reason:         fmt.Sprintf("teleport_%.0fm_in_%.0fs", d, dt),
				MaxObservedMPS: v,
			}
		}
		if v > limits.MaxSpeedMPS {
			report.DroppedPoints++
			continue
		}
		report.AcceptedPoints = append(report.AcceptedPoints, cur)
		last = cur
	}

	if len(report.AcceptedPoints) < limits.MinPointsForRun {
		return Report{Verdict: VerdictInvalid, Reason: "all_points_rejected", DroppedPoints: report.DroppedPoints}
	}
	if ctx.SensorAvailable && !ctx.SensorCadenceSeen && geo.TrackDistance(report.AcceptedPoints) > 500 {
		report.Verdict = VerdictSuspicious
		report.Reason = "no_cadence_while_moving"
	}
	return report
}
