package geo

import (
	"math"
	"testing"
	"time"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestSunPositions(t *testing.T) {
	// Berlin at the June solstice: maximum elevation 90 - 52.52 + 23.44.
	berlin, _ := time.LoadLocation("Europe/Berlin")
	p := Sun(time.Date(2024, 6, 21, 13, 0, 0, 0, berlin), 52.52, 13.405)
	if !near(p.Elevation, 60.8, 0.6) || !near(p.Azimuth, 176.0, 2) {
		t.Errorf("Berlin solstice noon: %+v", p)
	}
	// Sydney in winter: at solar noon the sun stands in the north at
	// 90° - |lat - declination| (declination on July 1 is +23.1°).
	syd, _ := time.LoadLocation("Australia/Sydney")
	d := SunDay(time.Date(2024, 7, 1, 0, 0, 0, 0, syd), syd, -33.87, 151.21, time.Hour, Shadow{})
	if !near(d.Noon.Elevation, 90-(33.87+23.1), 0.3) || !(d.Noon.Azimuth < 2 || d.Noon.Azimuth > 358) {
		t.Errorf("Sydney noon: %+v", d.Noon)
	}
	// Afternoon: sun in the north-west, shadow to the south-east and long.
	p = Sun(time.Date(2024, 7, 1, 15, 0, 0, 0, syd), -33.87, 151.21)
	if p.Azimuth < 290 || p.Azimuth > 330 || p.Elevation < 10 || p.Elevation > 25 {
		t.Errorf("Sydney afternoon: %+v", p)
	}
	if !near(p.ShadowAzimuth, math.Mod(p.Azimuth+180, 360), 0.01) || !near(p.ShadowRatio, 1/math.Tan(p.Elevation*math.Pi/180), 0.01) {
		t.Errorf("shadow: %+v", p)
	}
	// Equator at the March equinox: nearly overhead at noon.
	d = SunDay(time.Date(2024, 3, 20, 0, 0, 0, 0, time.UTC), time.UTC, 0, 0, time.Hour, Shadow{})
	if d.Noon.Elevation < 89 {
		t.Errorf("equinox: %+v", d.Noon)
	}
}

func TestSunDayAndMatch(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	date := time.Date(2024, 6, 21, 0, 0, 0, 0, berlin)
	// Shadow of the sun at 10:00.
	want := Sun(time.Date(2024, 6, 21, 10, 0, 0, 0, berlin), 52.52, 13.405)
	d := SunDay(date, berlin, 52.52, 13.405, 10*time.Minute, Shadow{Azimuth: want.ShadowAzimuth, Ratio: want.ShadowRatio, HasAz: true, HasRat: true})
	if len(d.Positions) != 144 {
		t.Errorf("positions: %d", len(d.Positions))
	}
	if d.Sunrise[11:16] < "04:40" || d.Sunrise[11:16] > "04:46" || d.Sunset[11:16] < "21:30" || d.Sunset[11:16] > "21:37" {
		t.Errorf("sunrise %s sunset %s", d.Sunrise, d.Sunset)
	}
	if len(d.Matches) == 0 || d.Matches[0].Time[11:16] != "10:00" {
		t.Errorf("matches: %+v", d.Matches)
	}
}
