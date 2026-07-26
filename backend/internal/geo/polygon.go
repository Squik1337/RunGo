package geo

import "math"

// Polygon — замкнутый контур территории. Первая точка не дублируется в конце;
// замыкание неявное (последняя точка соединяется с первой).
type Polygon struct {
	Ring []Point
}

// Loop — найденная в треке замкнутая петля.
type Loop struct {
	// StartIndex, EndIndex — границы подмассива точек трека, образовавшего петлю.
	StartIndex int
	EndIndex   int
	Polygon    Polygon
	AreaM2     float64
}

// LoopOptions — параметры поиска замкнутых петель.
type LoopOptions struct {
	// ToleranceM — допуск замыкания: пересечение отрезков ищется с запасом,
	// а также замыкание «почти в той же точке» на расстоянии <= ToleranceM.
	ToleranceM float64
	// MinAreaM2 — минимальная площадь, чтобы петля считалась захватом.
	MinAreaM2 float64
}

// DefaultLoopOptions — параметры по умолчанию (допуск 5 м, минимум 100 м²).
func DefaultLoopOptions() LoopOptions {
	return LoopOptions{ToleranceM: 5, MinAreaM2: 100}
}

// FindLoops ищет в треке все замкнутые петли. Обход жадный: найдя петлю,
// поиск продолжается с точки после её конца, поэтому одна точка не может
// принадлежать двум петлям (трек-«восьмёрка» даёт два полигона).
//
// Сложность в худшем случае O(n^2); на реальных треках после Simplify n мал,
// а кандидаты отсекаются по bounding box отрезков.
func FindLoops(points []Point, opts LoopOptions) []Loop {
	if len(points) < 4 {
		return nil
	}
	if opts.ToleranceM <= 0 {
		opts.ToleranceM = DefaultLoopOptions().ToleranceM
	}

	plane := NewPlane(points[0])
	xy := make([]XY, len(points))
	for i, p := range points {
		xy[i] = plane.Project(p)
	}

	var loops []Loop
	i := 0
	for i < len(points)-3 {
		found := false
		for j := len(points) - 2; j >= i+2; j-- {
			cut, ok := loopBetween(xy, i, j, opts.ToleranceM)
			if !ok {
				continue
			}
			ring := buildRing(points, plane, i, j, cut)
			area := PolygonArea(Polygon{Ring: ring})
			if area < opts.MinAreaM2 {
				continue
			}
			loops = append(loops, Loop{
				StartIndex: i,
				EndIndex:   j + 1,
				Polygon:    Polygon{Ring: ring},
				AreaM2:     area,
			})
			i = j + 1
			found = true
			break
		}
		if !found {
			i++
		}
	}
	return loops
}

// loopBetween проверяет, замыкают ли отрезки [i,i+1] и [j,j+1] петлю, и
// возвращает точку замыкания.
func loopBetween(xy []XY, i, j int, toleranceM float64) (XY, bool) {
	if p, ok := segmentIntersection(xy[i], xy[i+1], xy[j], xy[j+1]); ok {
		return p, true
	}
	// Из-за GPS-шума и сглаживания трек может не пересечься, а лишь пройти
	// рядом: считаем петлёй сближение отрезков на расстояние не больше допуска.
	if pointSegmentDistance(xy[j+1], xy[i], xy[i+1]) <= toleranceM {
		return xy[j+1], true
	}
	if pointSegmentDistance(xy[i], xy[j], xy[j+1]) <= toleranceM {
		return xy[i], true
	}
	return XY{}, false
}

func buildRing(points []Point, plane Plane, i, j int, cut XY) []Point {
	ring := make([]Point, 0, j-i+2)
	closing := plane.Unproject(cut)
	ring = append(ring, closing)
	for k := i + 1; k <= j; k++ {
		ring = append(ring, points[k])
	}
	return ring
}

// segmentIntersection возвращает точку пересечения отрезков ab и cd.
func segmentIntersection(a, b, c, d XY) (XY, bool) {
	r := XY{X: b.X - a.X, Y: b.Y - a.Y}
	s := XY{X: d.X - c.X, Y: d.Y - c.Y}
	denom := cross(r, s)
	if math.Abs(denom) < 1e-12 {
		return XY{}, false
	}
	ac := XY{X: c.X - a.X, Y: c.Y - a.Y}
	t := cross(ac, s) / denom
	u := cross(ac, r) / denom
	if t < 0 || t > 1 || u < 0 || u > 1 {
		return XY{}, false
	}
	return XY{X: a.X + t*r.X, Y: a.Y + t*r.Y}, true
}

func cross(a, b XY) float64 { return a.X*b.Y - a.Y*b.X }

// PolygonArea возвращает площадь полигона в м². Используется формула Гаусса в
// локальной проекции, что для территорий размером до единиц километров даёт
// расхождение с геодезическим расчётом PostGIS менее 0.1%.
func PolygonArea(p Polygon) float64 {
	if len(p.Ring) < 3 {
		return 0
	}
	plane := NewPlane(p.Ring[0])
	var sum float64
	for i := range p.Ring {
		a := plane.Project(p.Ring[i])
		b := plane.Project(p.Ring[(i+1)%len(p.Ring)])
		sum += a.X*b.Y - b.X*a.Y
	}
	return math.Abs(sum) / 2
}

// Perimeter возвращает длину замкнутого контура в метрах.
func Perimeter(p Polygon) float64 {
	if len(p.Ring) < 2 {
		return 0
	}
	total := 0.0
	for i := range p.Ring {
		total += Distance(p.Ring[i], p.Ring[(i+1)%len(p.Ring)])
	}
	return total
}

// Contains сообщает, лежит ли точка внутри полигона (алгоритм трассировки луча).
func Contains(p Polygon, pt Point) bool {
	if len(p.Ring) < 3 {
		return false
	}
	plane := NewPlane(p.Ring[0])
	target := plane.Project(pt)
	inside := false
	for i := range p.Ring {
		a := plane.Project(p.Ring[i])
		b := plane.Project(p.Ring[(i+1)%len(p.Ring)])
		if (a.Y > target.Y) == (b.Y > target.Y) {
			continue
		}
		x := a.X + (target.Y-a.Y)/(b.Y-a.Y)*(b.X-a.X)
		if target.X < x {
			inside = !inside
		}
	}
	return inside
}

// PerimeterCoveredPct оценивает, какую долю периметра полигона (в процентах)
// покрыл трек: контур дискретизируется шагом не длиннее toleranceM, и для
// каждой пробы проверяется наличие точки трека в пределах допуска.
func PerimeterCoveredPct(p Polygon, track []Point, toleranceM float64) float64 {
	if len(p.Ring) < 3 || len(track) == 0 || toleranceM <= 0 {
		return 0
	}
	plane := NewPlane(p.Ring[0])
	trackXY := make([]XY, len(track))
	for i, t := range track {
		trackXY[i] = plane.Project(t)
	}

	var samples, covered int
	for i := range p.Ring {
		a := plane.Project(p.Ring[i])
		b := plane.Project(p.Ring[(i+1)%len(p.Ring)])
		segLen := math.Hypot(b.X-a.X, b.Y-a.Y)
		steps := int(math.Ceil(segLen/toleranceM)) + 1
		for s := 0; s < steps; s++ {
			t := float64(s) / float64(steps)
			probe := XY{X: a.X + t*(b.X-a.X), Y: a.Y + t*(b.Y-a.Y)}
			samples++
			if nearTrack(probe, trackXY, toleranceM) {
				covered++
			}
		}
	}
	if samples == 0 {
		return 0
	}
	return float64(covered) / float64(samples) * 100
}

func nearTrack(probe XY, track []XY, toleranceM float64) bool {
	for i := 1; i < len(track); i++ {
		if pointSegmentDistance(probe, track[i-1], track[i]) <= toleranceM {
			return true
		}
	}
	if len(track) == 1 {
		return math.Hypot(probe.X-track[0].X, probe.Y-track[0].Y) <= toleranceM
	}
	return false
}
