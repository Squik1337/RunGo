// Package geo содержит геометрические примитивы и алгоритмы обработки треков:
// расстояния на сфере, локальная проекция, сглаживание, упрощение и площадь.
package geo

import "math"

// EarthRadiusM — средний радиус Земли (WGS84), метры.
const EarthRadiusM = 6371008.8

// Point — точка трека в WGS84 с временем в секундах от начала пробежки.
type Point struct {
	Lat       float64
	Lon       float64
	TimeS     float64
	AltitudeM float64
	AccuracyM float64
	SpeedMPS  float64
	HeartRate int
	Cadence   int
}

// Distance возвращает расстояние по большой окружности между точками в метрах.
func Distance(a, b Point) float64 {
	lat1 := rad(a.Lat)
	lat2 := rad(b.Lat)
	dLat := lat2 - lat1
	dLon := rad(b.Lon - a.Lon)

	sinLat := math.Sin(dLat / 2)
	sinLon := math.Sin(dLon / 2)
	h := sinLat*sinLat + math.Cos(lat1)*math.Cos(lat2)*sinLon*sinLon
	return 2 * EarthRadiusM * math.Asin(math.Min(1, math.Sqrt(h)))
}

// TrackDistance — суммарная длина ломаной по точкам трека, метры.
func TrackDistance(points []Point) float64 {
	var total float64
	for i := 1; i < len(points); i++ {
		total += Distance(points[i-1], points[i])
	}
	return total
}

// ElevationGain — суммарный набор высоты; приращения меньше noiseM игнорируются.
func ElevationGain(points []Point, noiseM float64) float64 {
	var gain float64
	for i := 1; i < len(points); i++ {
		d := points[i].AltitudeM - points[i-1].AltitudeM
		if d > noiseM {
			gain += d
		}
	}
	return gain
}

// Plane — локальная равнопромежуточная проекция (метры) с началом в Origin.
// Пригодна для треков размером до нескольких километров: искажение < 0.1%.
type Plane struct {
	Origin Point
	cosLat float64
}

// NewPlane создаёт проекцию с началом в первой точке трека.
func NewPlane(origin Point) Plane {
	return Plane{Origin: origin, cosLat: math.Cos(rad(origin.Lat))}
}

// XY — вектор в локальной проекции, метры.
type XY struct {
	X float64
	Y float64
}

// Project переводит географическую точку в локальные метры.
func (p Plane) Project(pt Point) XY {
	return XY{
		X: rad(pt.Lon-p.Origin.Lon) * EarthRadiusM * p.cosLat,
		Y: rad(pt.Lat-p.Origin.Lat) * EarthRadiusM,
	}
}

// Unproject переводит локальные метры обратно в широту и долготу.
func (p Plane) Unproject(v XY) Point {
	return Point{
		Lat: p.Origin.Lat + deg(v.Y/EarthRadiusM),
		Lon: p.Origin.Lon + deg(v.X/(EarthRadiusM*p.cosLat)),
	}
}

func rad(deg float64) float64 { return deg * math.Pi / 180 }
func deg(rad float64) float64 { return rad * 180 / math.Pi }
