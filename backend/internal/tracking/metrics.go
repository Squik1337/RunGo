// Package tracking содержит обработку сырых треков: метрики пробежки,
// предобработку точек и античит-проверки.
package tracking

import (
	"math"

	"github.com/Squik1337/RunGo/backend/internal/geo"
)

// Split — километровый отрезок пробежки.
type Split struct {
	KM           int
	DurationS    float64
	AvgHeartRate int
}

// Metrics — агрегированные показатели пробежки.
type Metrics struct {
	DistanceM      float64
	DurationS      float64
	AvgPaceSPerKM  float64
	MaxSpeedMPS    float64
	ElevationGainM float64
	AvgHeartRate   int
	AvgCadence     int
	Splits         []Split
}

// Preprocess готовит трек к анализу: фильтрует по точности, сглаживает
// фильтром Калмана и упрощает алгоритмом RDP с допуском epsilonM.
func Preprocess(points []geo.Point, epsilonM float64) []geo.Point {
	filtered := geo.FilterAccuracy(points, 50)
	smoothed := geo.Kalman(filtered, geo.DefaultKalman())
	return geo.Simplify(smoothed, epsilonM)
}

// Compute считает метрики по сырым (не упрощённым) точкам трека.
func Compute(points []geo.Point) Metrics {
	var m Metrics
	if len(points) == 0 {
		return m
	}
	m.DurationS = points[len(points)-1].TimeS - points[0].TimeS
	m.ElevationGainM = geo.ElevationGain(points, 1)

	var hrSum, hrCount, cadSum, cadCount int
	if points[0].HeartRate > 0 {
		hrSum, hrCount = points[0].HeartRate, 1
	}
	if points[0].Cadence > 0 {
		cadSum, cadCount = points[0].Cadence, 1
	}

	nextSplitM := 1000.0
	splitStartS := points[0].TimeS
	splitHRSum, splitHRCount := hrSum, hrCount

	for i := 1; i < len(points); i++ {
		prev, cur := points[i-1], points[i]
		d := geo.Distance(prev, cur)
		dt := cur.TimeS - prev.TimeS
		if dt > 0 {
			if v := d / dt; v > m.MaxSpeedMPS {
				m.MaxSpeedMPS = v
			}
		}
		m.DistanceM += d

		if cur.HeartRate > 0 {
			hrSum += cur.HeartRate
			hrCount++
			splitHRSum += cur.HeartRate
			splitHRCount++
		}
		if cur.Cadence > 0 {
			cadSum += cur.Cadence
			cadCount++
		}

		for m.DistanceM >= nextSplitM {
			split := Split{KM: int(nextSplitM / 1000), DurationS: cur.TimeS - splitStartS}
			if splitHRCount > 0 {
				split.AvgHeartRate = int(math.Round(float64(splitHRSum) / float64(splitHRCount)))
			}
			m.Splits = append(m.Splits, split)
			splitStartS = cur.TimeS
			splitHRSum, splitHRCount = 0, 0
			nextSplitM += 1000
		}
	}

	if hrCount > 0 {
		m.AvgHeartRate = int(math.Round(float64(hrSum) / float64(hrCount)))
	}
	if cadCount > 0 {
		m.AvgCadence = int(math.Round(float64(cadSum) / float64(cadCount)))
	}
	if m.DistanceM > 0 && m.DurationS > 0 {
		m.AvgPaceSPerKM = m.DurationS / (m.DistanceM / 1000)
	}
	return m
}
