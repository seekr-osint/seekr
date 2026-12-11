// Package geo has helpers for geolocating photos: the sun's position for a
// place and time (NOAA solar position algorithm) and the shadows it casts.
package geo

import (
	"math"
	"time"
)

// SunPos is the sun's position as seen from a place.
type SunPos struct {
	Time string `json:"time"`
	// Azimuth in degrees clockwise from north.
	Azimuth float64 `json:"azimuth"`
	// Elevation in degrees above the horizon (refraction corrected).
	Elevation float64 `json:"elevation"`
	// ShadowAzimuth is the direction a vertical object's shadow points to.
	ShadowAzimuth float64 `json:"shadow_azimuth"`
	// ShadowRatio is shadow length divided by object height; 0 when the
	// sun is below the horizon.
	ShadowRatio float64 `json:"shadow_ratio"`
}

func rad(d float64) float64 { return d * math.Pi / 180 }
func deg(r float64) float64 { return r * 180 / math.Pi }

// Sun computes the sun position at t for latitude/longitude in degrees.
func Sun(t time.Time, lat, lon float64) SunPos {
	t = t.UTC()
	jd := float64(t.Unix())/86400 + 2440587.5
	jc := (jd - 2451545) / 36525

	geomMeanLong := math.Mod(280.46646+jc*(36000.76983+jc*0.0003032), 360)
	geomMeanAnom := 357.52911 + jc*(35999.05029-0.0001537*jc)
	ecc := 0.016708634 - jc*(0.000042037+0.0000001267*jc)
	center := math.Sin(rad(geomMeanAnom))*(1.914602-jc*(0.004817+0.000014*jc)) +
		math.Sin(rad(2*geomMeanAnom))*(0.019993-0.000101*jc) + math.Sin(rad(3*geomMeanAnom))*0.000289
	trueLong := geomMeanLong + center
	appLong := trueLong - 0.00569 - 0.00478*math.Sin(rad(125.04-1934.136*jc))
	meanObliq := 23 + (26+(21.448-jc*(46.815+jc*(0.00059-jc*0.001813)))/60)/60
	obliqCorr := meanObliq + 0.00256*math.Cos(rad(125.04-1934.136*jc))
	decl := deg(math.Asin(math.Sin(rad(obliqCorr)) * math.Sin(rad(appLong))))
	y := math.Pow(math.Tan(rad(obliqCorr/2)), 2)
	eqTime := 4 * deg(y*math.Sin(2*rad(geomMeanLong))-2*ecc*math.Sin(rad(geomMeanAnom))+
		4*ecc*y*math.Sin(rad(geomMeanAnom))*math.Cos(2*rad(geomMeanLong))-
		0.5*y*y*math.Sin(4*rad(geomMeanLong))-1.25*ecc*ecc*math.Sin(2*rad(geomMeanAnom)))

	minutes := float64(t.Hour()*60+t.Minute()) + float64(t.Second())/60
	trueSolarTime := math.Mod(minutes+eqTime+4*lon, 1440)
	hourAngle := trueSolarTime/4 - 180
	if trueSolarTime < 0 {
		hourAngle = trueSolarTime/4 + 180
	}
	zenith := deg(math.Acos(math.Sin(rad(lat))*math.Sin(rad(decl)) + math.Cos(rad(lat))*math.Cos(rad(decl))*math.Cos(rad(hourAngle))))
	elev := 90 - zenith

	// Atmospheric refraction.
	var refr float64
	switch {
	case elev > 85:
	case elev > 5:
		te := math.Tan(rad(elev))
		refr = 58.1/te - 0.07/math.Pow(te, 3) + 0.000086/math.Pow(te, 5)
	case elev > -0.575:
		refr = 1735 + elev*(-518.2+elev*(103.4+elev*(-12.79+elev*0.711)))
	default:
		refr = -20.772 / math.Tan(rad(elev))
	}
	elev += refr / 3600

	var az float64
	denom := math.Cos(rad(lat)) * math.Sin(rad(zenith))
	if math.Abs(denom) > 1e-9 {
		c := (math.Sin(rad(lat))*math.Cos(rad(zenith)) - math.Sin(rad(decl))) / denom
		c = math.Max(-1, math.Min(1, c))
		a := deg(math.Acos(c))
		if hourAngle > 0 {
			az = math.Mod(a+180, 360)
		} else {
			az = math.Mod(540-a, 360)
		}
	} else if lat > 0 {
		az = 180
	}
	p := SunPos{Time: t.Format(time.RFC3339), Azimuth: round(az, 2), Elevation: round(elev, 2), ShadowAzimuth: round(math.Mod(az+180, 360), 2)}
	if elev > 0.5 {
		p.ShadowRatio = round(1/math.Tan(rad(elev)), 3)
	}
	return p
}

func round(v float64, n int) float64 {
	f := math.Pow(10, float64(n))
	return math.Round(v*f) / f
}

// Day is the sun's course over one local day.
type Day struct {
	Positions []SunPos `json:"positions"`
	Sunrise   string   `json:"sunrise,omitempty"`
	Sunset    string   `json:"sunset,omitempty"`
	Noon      SunPos   `json:"noon"`
	// Matches are the times that best fit a measured shadow, best first.
	Matches []Match `json:"matches"`
}

// Match is a time whose shadow fits the measured one.
type Match struct {
	SunPos
	// Error is the combined difference in degrees (azimuth) and in
	// elevation-equivalent degrees (ratio); lower is better.
	Error float64 `json:"error"`
}

// Shadow describes a measured shadow; zero fields are unknown.
type Shadow struct {
	Azimuth float64 // direction the shadow points to, degrees from north
	Ratio   float64 // shadow length / object height
	HasAz   bool
	HasRat  bool
}

// SunDay computes positions every step for the local day of date in loc,
// sunrise and sunset, and the times matching a shadow.
func SunDay(date time.Time, loc *time.Location, lat, lon float64, step time.Duration, sh Shadow) Day {
	start := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	var d Day
	d.Positions = []SunPos{}
	d.Matches = []Match{}
	prev := Sun(start, lat, lon)
	best := prev
	fine := time.Minute
	for t := start.Add(fine); !t.After(end); t = t.Add(fine) {
		p := Sun(t, lat, lon)
		local := t.In(loc).Format(time.RFC3339)
		if prev.Elevation < -0.833 && p.Elevation >= -0.833 && d.Sunrise == "" {
			d.Sunrise = local
		}
		if prev.Elevation >= -0.833 && p.Elevation < -0.833 {
			d.Sunset = local
		}
		if p.Elevation > best.Elevation {
			best = p
			best.Time = local
		}
		if t.Sub(start)%step == 0 {
			p.Time = local
			d.Positions = append(d.Positions, p)
			if (sh.HasAz || sh.HasRat) && p.Elevation > 0.5 {
				e := 0.0
				if sh.HasAz {
					diff := math.Abs(math.Mod(p.ShadowAzimuth-sh.Azimuth+540, 360) - 180)
					e += diff
				}
				if sh.HasRat && sh.Ratio > 0 {
					e += math.Abs(p.Elevation - deg(math.Atan(1/sh.Ratio)))
				}
				d.Matches = append(d.Matches, Match{SunPos: p, Error: round(e, 2)})
			}
		}
		prev = p
	}
	d.Noon = best
	sortMatches(d.Matches)
	if len(d.Matches) > 5 {
		d.Matches = d.Matches[:5]
	}
	return d
}

func sortMatches(m []Match) {
	for i := 1; i < len(m); i++ {
		for j := i; j > 0 && m[j].Error < m[j-1].Error; j-- {
			m[j], m[j-1] = m[j-1], m[j]
		}
	}
}
