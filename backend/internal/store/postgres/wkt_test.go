package postgres

import (
	"testing"

	"github.com/Squik1337/RunGo/backend/internal/geo"
)

func TestPolygonWKTRoundTrip(t *testing.T) {
	ring := []geo.Point{
		{Lat: 55.75, Lon: 37.62},
		{Lat: 55.751, Lon: 37.62},
		{Lat: 55.751, Lon: 37.621},
		{Lat: 55.75, Lon: 37.621},
	}
	wkt, err := polygonWKT(geo.Polygon{Ring: ring})
	if err != nil {
		t.Fatalf("сериализация: %v", err)
	}

	parsed, err := parsePolygonWKT(wkt)
	if err != nil {
		t.Fatalf("разбор: %v", err)
	}
	if len(parsed) != len(ring) {
		t.Fatalf("вершин = %d, ожидалось %d", len(parsed), len(ring))
	}
	for i, p := range parsed {
		if p.Lat != ring[i].Lat || p.Lon != ring[i].Lon {
			t.Fatalf("вершина %d = %+v, ожидалась %+v", i, p, ring[i])
		}
	}
}

func TestPolygonWKTRejectsShortRing(t *testing.T) {
	if _, err := polygonWKT(geo.Polygon{Ring: []geo.Point{{Lat: 1, Lon: 1}, {Lat: 2, Lon: 2}}}); err == nil {
		t.Fatal("контур из двух вершин должен отклоняться")
	}
}

func TestParsePolygonWKTErrors(t *testing.T) {
	cases := []string{
		"POINT(1 2)",
		"POLYGON",
		"POLYGON((1 1, 2 2))",
		"POLYGON((1, 2 2, 3 3, 1 1))",
		"POLYGON((x 1, 2 2, 3 3, x 1))",
		"POLYGON((1 y, 2 2, 3 3, 1 y))",
	}
	for _, wkt := range cases {
		if _, err := parsePolygonWKT(wkt); err == nil {
			t.Fatalf("%q должен приводить к ошибке", wkt)
		}
	}
}

// PostGIS может вернуть полигон с внутренним контуром — берётся только внешний.
func TestParsePolygonWKTIgnoresInnerRing(t *testing.T) {
	ring, err := parsePolygonWKT("POLYGON((0 0, 4 0, 4 4, 0 4, 0 0), (1 1, 2 1, 2 2, 1 1))")
	if err != nil {
		t.Fatalf("разбор: %v", err)
	}
	if len(ring) != 4 {
		t.Fatalf("вершин внешнего контура = %d, ожидалось 4", len(ring))
	}
}
