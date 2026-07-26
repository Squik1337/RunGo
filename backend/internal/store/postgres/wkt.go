package postgres

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Squik1337/RunGo/backend/internal/geo"
)

// polygonWKT переводит полигон в WKT, явно замыкая контур: PostGIS требует
// совпадения первой и последней вершины.
func polygonWKT(p geo.Polygon) (string, error) {
	if len(p.Ring) < 3 {
		return "", errors.New("полигон должен содержать не менее трёх вершин")
	}
	var b strings.Builder
	b.WriteString("POLYGON((")
	for i, pt := range p.Ring {
		if i > 0 {
			b.WriteString(", ")
		}
		writeCoord(&b, pt)
	}
	b.WriteString(", ")
	writeCoord(&b, p.Ring[0])
	b.WriteString("))")
	return b.String(), nil
}

func writeCoord(b *strings.Builder, pt geo.Point) {
	b.WriteString(strconv.FormatFloat(pt.Lon, 'f', -1, 64))
	b.WriteByte(' ')
	b.WriteString(strconv.FormatFloat(pt.Lat, 'f', -1, 64))
}

// parsePolygonWKT читает внешний контур POLYGON, отбрасывая замыкающую вершину,
// потому что geo.Polygon хранит контур без дубликата.
func parsePolygonWKT(wkt string) ([]geo.Point, error) {
	open := strings.Index(wkt, "((")
	close := strings.Index(wkt, "))")
	if !strings.HasPrefix(wkt, "POLYGON") || open < 0 || close < open {
		return nil, fmt.Errorf("неподдерживаемая геометрия: %q", wkt)
	}
	// Внутренние контуры RunGo не использует, поэтому берём первый.
	body := wkt[open+2 : close]
	if idx := strings.Index(body, ")"); idx >= 0 {
		body = body[:idx]
	}

	parts := strings.Split(body, ",")
	ring := make([]geo.Point, 0, len(parts))
	for _, part := range parts {
		fields := strings.Fields(strings.TrimSpace(part))
		if len(fields) < 2 {
			return nil, fmt.Errorf("некорректная вершина: %q", part)
		}
		lon, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			return nil, fmt.Errorf("некорректная долгота %q: %w", fields[0], err)
		}
		lat, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return nil, fmt.Errorf("некорректная широта %q: %w", fields[1], err)
		}
		ring = append(ring, geo.Point{Lat: lat, Lon: lon})
	}
	if len(ring) > 1 && ring[0] == ring[len(ring)-1] {
		ring = ring[:len(ring)-1]
	}
	if len(ring) < 3 {
		return nil, errors.New("контур короче трёх вершин")
	}
	return ring, nil
}
