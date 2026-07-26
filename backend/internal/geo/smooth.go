package geo

import "math"

// FilterAccuracy отбрасывает точки с погрешностью хуже maxAccuracyM.
// Точки с нулевой (неизвестной) погрешностью сохраняются.
func FilterAccuracy(points []Point, maxAccuracyM float64) []Point {
	out := make([]Point, 0, len(points))
	for _, p := range points {
		if p.AccuracyM > 0 && p.AccuracyM > maxAccuracyM {
			continue
		}
		out = append(out, p)
	}
	return out
}

// KalmanOptions — параметры одномерного фильтра Калмана (модель случайного
// блуждания), применяемого к широте и долготе независимо.
type KalmanOptions struct {
	// ProcessNoiseMPS — ожидаемая скорость изменения позиции, м/с.
	ProcessNoiseMPS float64
	// DefaultAccuracyM — погрешность измерения, если точка её не сообщает.
	DefaultAccuracyM float64
}

// DefaultKalman — параметры, подобранные под бюджетные GPS-чипсеты.
func DefaultKalman() KalmanOptions {
	return KalmanOptions{ProcessNoiseMPS: 3, DefaultAccuracyM: 15}
}

// Kalman сглаживает трек, подавляя GPS-шум. Применяются два прохода (вперёд и
// назад), результаты объединяются по обратным дисперсиям — это убирает
// запаздывание односторонней фильтрации, из-за которого концы трека
// «срезались» и петля не замыкалась. Время, высота и данные датчиков
// сохраняются без изменений.
func Kalman(points []Point, opts KalmanOptions) []Point {
	if len(points) < 2 {
		return append([]Point(nil), points...)
	}
	if opts.ProcessNoiseMPS <= 0 {
		opts.ProcessNoiseMPS = DefaultKalman().ProcessNoiseMPS
	}
	if opts.DefaultAccuracyM <= 0 {
		opts.DefaultAccuracyM = DefaultKalman().DefaultAccuracyM
	}

	plane := NewPlane(points[0])
	measured := make([]XY, len(points))
	for i, p := range points {
		measured[i] = plane.Project(p)
	}

	fwd, fwdVar := kalmanPass(points, measured, opts, false)
	bwd, bwdVar := kalmanPass(points, measured, opts, true)

	out := make([]Point, len(points))
	for i, p := range points {
		wf, wb := 1/fwdVar[i], 1/bwdVar[i]
		fused := XY{
			X: (fwd[i].X*wf + bwd[i].X*wb) / (wf + wb),
			Y: (fwd[i].Y*wf + bwd[i].Y*wb) / (wf + wb),
		}
		smoothed := plane.Unproject(fused)
		p.Lat, p.Lon = smoothed.Lat, smoothed.Lon
		out[i] = p
	}
	return out
}

// kalmanPass выполняет один проход фильтра; при reverse=true трек проходится
// от конца к началу, результат возвращается в исходном порядке.
func kalmanPass(points []Point, measured []XY, opts KalmanOptions, reverse bool) ([]XY, []float64) {
	n := len(points)
	states := make([]XY, n)
	variances := make([]float64, n)

	idx := func(k int) int {
		if reverse {
			return n - 1 - k
		}
		return k
	}

	first := idx(0)
	state := measured[first]
	variance := measurementVariance(points[first], opts)
	states[first], variances[first] = state, variance

	for k := 1; k < n; k++ {
		cur, prev := idx(k), idx(k-1)
		dt := math.Abs(points[cur].TimeS - points[prev].TimeS)
		// Неопределённость позиции растёт линейно со временем (бегун мог
		// сместиться на ProcessNoiseMPS*dt), поэтому дисперсия — квадрат
		// возможного смещения. При редких отсчётах фильтр почти не сглаживает
		// и не «срезает» повороты, при записи 1 Гц шум подавляется сильно.
		displacement := dt * opts.ProcessNoiseMPS
		variance += displacement * displacement

		measVar := measurementVariance(points[cur], opts)
		gain := variance / (variance + measVar)
		state = XY{
			X: state.X + gain*(measured[cur].X-state.X),
			Y: state.Y + gain*(measured[cur].Y-state.Y),
		}
		variance *= 1 - gain
		states[cur], variances[cur] = state, variance
	}
	return states, variances
}

func measurementVariance(p Point, opts KalmanOptions) float64 {
	acc := p.AccuracyM
	if acc <= 0 {
		acc = opts.DefaultAccuracyM
	}
	return acc * acc
}

// Simplify упрощает трек алгоритмом Ramer–Douglas–Peucker с допуском epsilonM
// (в метрах). Первая и последняя точки всегда сохраняются.
func Simplify(points []Point, epsilonM float64) []Point {
	if len(points) < 3 || epsilonM <= 0 {
		return append([]Point(nil), points...)
	}
	plane := NewPlane(points[0])
	projected := make([]XY, len(points))
	for i, p := range points {
		projected[i] = plane.Project(p)
	}

	keep := make([]bool, len(points))
	keep[0] = true
	keep[len(points)-1] = true
	rdp(projected, 0, len(points)-1, epsilonM, keep)

	out := make([]Point, 0, len(points))
	for i, k := range keep {
		if k {
			out = append(out, points[i])
		}
	}
	return out
}

func rdp(pts []XY, first, last int, epsilon float64, keep []bool) {
	if last <= first+1 {
		return
	}
	maxDist, index := -1.0, first
	for i := first + 1; i < last; i++ {
		if d := pointSegmentDistance(pts[i], pts[first], pts[last]); d > maxDist {
			maxDist, index = d, i
		}
	}
	if maxDist <= epsilon {
		return
	}
	keep[index] = true
	rdp(pts, first, index, epsilon, keep)
	rdp(pts, index, last, epsilon, keep)
}

func pointSegmentDistance(p, a, b XY) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	if dx == 0 && dy == 0 {
		return math.Hypot(p.X-a.X, p.Y-a.Y)
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / (dx*dx + dy*dy)
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(p.X-(a.X+t*dx), p.Y-(a.Y+t*dy))
}
